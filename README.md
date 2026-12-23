# msd-prewarm

> Lightweight OpenWrt `msd_lite` sidecar for IPTV multicast GOP/keyframe pre-warming and fast channel switching (local FCC alternative without ISP FCC).

OpenWrt / iStoreOS 路由器上配合 `msd_lite`（组播转换）使用的轻量级 **IPTV 邻频预热伴侣（组播预热）**，纯 Go 标准库编写，零外部依赖，自带 LuCI 网页配置界面。

> **注意**：目前仅支持配合 **`msd_lite`** 使用，**暂不支持 `udpxy`**。

## 为什么需要它？

在没有运营商官方 FCC（Fast Channel Change）的地区（例如北京联通 IPTV），每次冷切频道都要等运营商组播流发出下一个关键帧（GOP 约 1 秒），叠加播放器探测耗时，换台往往需要 1.5~2 秒以上。

`msd_lite` 本身已经自带 `precache` 环形缓冲，对**已经在拉流**的频道新客户端连入时只需 ~20–50 ms 即可吐出缓存。`msd-prewarm` 利用这一特性，在路由器本地通过**邻频预拉流**实现“**本地模拟 FCC**”效果，显著缩短换台等待时间、提升秒切体验：

1. 实时监听 `msd_lite` 日志（默认通过 OpenWrt `logread -f`，也支持指定 `-log-file`）；
2. 识别真实播放设备（如 Apple TV / 电视盒子）的 `attached` / `deattached` 事件，并按 IP 自动忽略本机预热连接，杜绝死循环；
3. 根据 M3U 播放列表顺序，在路由器本机后台预拉当前频道前后相邻的 `N` 个频道，让切台直接命中 `msd_lite` 内存缓存；
4. 支持 **`on_switch` 逛台触发模式**：首次打开第一个台不预热；发生换台后才开启预热，连续停止换台超过 `prewarm_ttl`（默认 `30s`）自动收起，所有设备断开超过 `idle`（默认 `60s`）自动清理。

## 安装（推荐 `.ipk` 一体包）

从 [GitHub Releases](https://github.com/Sowevo/msd-prewarm/releases) 下载对应路由器架构的 `.ipk`（已同时包含主程序、`procd` 服务、默认配置和 **LuCI「服务 → 组播预热」界面**）：

- x86_64 软路由（iStoreOS / OpenWrt x86）：`msd-prewarm_*_x86_64.ipk`
- ARM64 路由器：`msd-prewarm_*_aarch64_generic.ipk`

在路由器上安装（或在 LuCI「系统 → 软件包 → 上传软件包」直接上传安装）：

```sh
opkg install msd-prewarm_*_x86_64.ipk
```

安装完成后刷新路由器后台，在 **「服务 → 组播预热」** 即可看到配置页面；默认会自动从 `msd_lite` 配置读取监听地址，也可随时在网页中调整窗口大小与 M3U 地址。

## `msd_lite` 必须配置项（重要）

- **必须将 `msd_lite` 的日志级别（`loglevel`）设为「信息」（Info / `6`）及以上**：`msd_lite` 默认日志级别为「紧急」（`0`），不会输出客户端连接/断开日志，导致 `msd-prewarm` 无法感知换台事件。
- **建议调大预缓存大小（`precache_size`）**：以下数值**仅针对北京联通实测情况**（关键帧 GOP 间隔固定为 **1 秒**，1080p 码率约 `8 Mbps` 需 `~1.5–2 MB` 才稳含 1 个关键帧，4K 码率约 `37 Mbps` 需 `~5 MB`，对应环形缓冲区大小 `ring_buffer_size` 建议 `8192`）。其他地区/运营商可按 `码率(Mbps) × GOP间隔(秒) × 125 KB` 适当留余量估算（并确保 `ring_buffer_size ≥ precache_size`）。
- LuCI **「服务 → 组播预热」** 页面会自动检查 `msd_lite` 的日志级别与预缓存配置并给出状态提示。

```sh
# 必须开启日志级别 6 以便输出客户端连接事件
uci set msd_lite.@instance[0].loglevel='6'

# 仅看 1080p 推荐 2048；兼顾 4K HDR 建议 8192 + 5120
uci set msd_lite.@instance[0].ring_buffer_size='8192'
uci set msd_lite.@instance[0].precache_size='5120'

uci commit msd_lite
/etc/init.d/msd_lite restart
```

查看预热运行日志：

```sh
logread -f -e msd-prewarm
```

## 本地编译与打包

```sh
# 仅编译二进制
make build-amd64
make build-arm64

# 编译并打一体化 .ipk 包
make VERSION=0.1.0 ipk-all
```

## 命令行参数

| 参数 | 默认值 | 说明 |
| :--- | :--- | :--- |
| `-msd-addr` | `10.0.0.1:23234` | `msd_lite` HTTP 监听地址 |
| `-m3u-url` | Beijing-IPTV 联通组播 | M3U 播放列表 URL 或本地文件路径 |
| `-m3u-cache` | `/tmp/msd-prewarm.m3u` | M3U 本地缓存兜底路径 |
| `-refresh` | `6h` | M3U 自动刷新间隔 |
| `-before` | `2` | 向前预热频道数 |
| `-after` | `2` | 向后预热频道数 |
| `-trigger` | `on_switch` | `on_switch`（切台后触发）或 `always`（首播即触发） |
| `-prewarm-ttl` | `30s` | 停止换台后关闭预热的超时时间（`0` 不超时） |
| `-idle` | `60s` | 全部真实客户端断开后清空预热与历史状态 |
| `-ignore-ip` | `10.0.0.1,127.0.0.1` | 忽略的客户端 IP（逗号分隔，用于过滤自身预热连接） |
| `-log-file` | `""` | `msd_lite` 日志文件路径；留空则直接读取 `logread -f` |
| `-v` | `false` | 输出详细调试日志 |

## 参考

- [Beijing-IPTV](https://github.com/qwerttvv/Beijing-IPTV) — 北京联通组播 M3U 频道列表来源
- [msd_lite](https://github.com/rozhuk-im/msd_lite) — 轻量级 IPTV 组播转 HTTP 代理
- [北京联通沃方宽看 IPTV，除了 udpxy 还可以用 msd_lite](https://sowevo.com/2026-12-21-beijing-unicom-iptv/) — 背景与路由器配置记录
