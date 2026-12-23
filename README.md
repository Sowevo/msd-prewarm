# msd-prewarm

OpenWrt / iStoreOS 路由器上配合 `msd_lite` 使用的轻量级 **IPTV 邻频预热伴侣（Sidecar）**，纯 Go 标准库编写，零外部依赖。

## 为什么需要它？

在没有运营商官方 FCC（Fast Channel Change）的地区（例如北京联通 IPTV），每次冷切频道都要等运营商组播流发出下一个关键帧（GOP 约 1 秒），叠加播放器探测耗时，换台往往需要 1.5~2 秒以上。

`msd_lite` 本身已经自带 `precache` 环形缓冲，对**已经在拉流**的频道新客户端连入时只需 ~20–50 ms 即可吐出缓存。`msd-prewarm` 利用这一特性，在路由器本地模拟“邻频预热”：

1. 实时监听 `msd_lite` 日志（默认通过 OpenWrt `logread -f`，也支持指定 `-log-file`）；
2. 识别真实播放设备（如 Apple TV / 电视盒子）的 `attached` / `deattached` 事件，并按 IP 自动忽略本机预热连接，杜绝死循环；
3. 根据 M3U 播放列表顺序，在路由器本机后台预拉当前频道前后相邻的 `N` 个频道，让切台直接命中 `msd_lite` 内存缓存；
4. 支持 **`on_switch` 逛台触发模式**：首次打开第一个台不预热；发生切台后才开启预热，停在同一个台超过 `prewarm_ttl`（默认 `30s`）自动收起，所有设备断开超过 `idle`（默认 `60s`）自动清理。

## `msd_lite` 推荐配置

`msd_lite` 默认 `loglevel` 为 `0` 且 `precache_size` 偏小（1080p ~8 Mbps 需要 ~1.5–2 MB 才稳含 1 个关键帧，4K ~37 Mbps 需要 ~5 MB）：

```sh
# 必须开启日志级别 6 以便输出客户端连接事件
uci set msd_lite.@instance[0].loglevel='6'

# 仅看 1080p 推荐 2048；兼顾 4K HDR 建议 8192 + 5120
uci set msd_lite.@instance[0].ring_buffer_size='8192'
uci set msd_lite.@instance[0].precache_size='5120'

uci commit msd_lite
/etc/init.d/msd_lite restart
```

## 编译

```sh
# Linux x86_64 (iStoreOS / x86 软路由)
make build-amd64

# Linux arm64 (ARM 软路由)
make build-arm64
```

## OpenWrt 部署

```sh
# 1. 上传二进制并赋权
scp dist/msd-prewarm-linux-amd64 root@10.0.0.1:/usr/bin/msd-prewarm
ssh root@10.0.0.1 'chmod +x /usr/bin/msd-prewarm'

# 2. 上传 UCI 配置与 procd 服务脚本
scp openwrt/msd_prewarm.config root@10.0.0.1:/etc/config/msd_prewarm
scp openwrt/msd_prewarm.init root@10.0.0.1:/etc/init.d/msd_prewarm
ssh root@10.0.0.1 'chmod +x /etc/init.d/msd_prewarm && /etc/init.d/msd_prewarm enable && /etc/init.d/msd_prewarm start'
```

查看运行日志：

```sh
logread -f -e msd-prewarm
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
| `-trigger` | `on_switch` | `on_switch`（切台才触发）或 `always`（首播即触发） |
| `-prewarm-ttl` | `30s` | 停留在同一频道超时后自动停掉预热（`0` 不超时） |
| `-idle` | `60s` | 全部真实客户端断开后清空预热与历史状态 |
| `-ignore-ip` | `10.0.0.1,127.0.0.1` | 忽略的客户端 IP（逗号分隔，用于过滤自身预热连接） |
| `-log-file` | `""` | 外部日志文件路径；留空则直接读取 `logread -f` |
| `-v` | `false` | 输出详细调试日志 |

## 参考

- [Beijing-IPTV](https://github.com/qwerttvv/Beijing-IPTV) — 北京联通组播 M3U 频道列表来源
- [msd_lite](https://github.com/rozhuk-im/msd_lite) — 轻量级 IPTV 组播转 HTTP 代理
- [北京联通沃方宽看 IPTV，除了 udpxy 还可以用 msd_lite](https://sowevo.com/2026-12-21-beijing-unicom-iptv/) — 背景与路由器配置记录
