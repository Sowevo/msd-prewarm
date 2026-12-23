'use strict';
'require view';
'require form';
'require rpc';
'require poll';
'require uci';

var callServiceList = rpc.declare({
	object: 'service',
	method: 'list',
	params: [ 'name' ],
	expect: { '': {} }
});

function getServiceStatus() {
	return L.resolveDefault(callServiceList('msd_prewarm'), {}).then(function(res) {
		try {
			var instances = res['msd_prewarm'] && res['msd_prewarm']['instances'];
			if (instances) {
				for (var key in instances) {
					if (instances[key] && instances[key].running)
						return true;
				}
			}
		} catch (e) {}
		return false;
	});
}

function renderStatus(isRunning) {
	var spanStyle = isRunning
		? 'color:#15803d;font-weight:bold;'
		: 'color:#b91c1c;font-weight:bold;';
	var text = isRunning ? '运行中' : '未运行';
	return E('span', { style: spanStyle }, [ text ]);
}

function detectMsdAddr() {
	var sections = uci.sections('msd_lite', 'instance');
	if (!sections || !sections.length)
		return null;
	var addrs = sections[0].address;
	var first = Array.isArray(addrs) ? addrs[0] : addrs;
	if (!first)
		return null;
	return String(first).replace(/^0\.0\.0\.0:/, '127.0.0.1:');
}

var LOG_LEVEL_NAMES = {
	0: '紧急', 1: '警报', 2: '严重', 3: '错误',
	4: '警告', 5: '注意', 6: '信息', 7: '调试'
};

function checkMsdConfig() {
	var sections = uci.sections('msd_lite', 'instance');
	if (!sections || !sections.length) {
		return {
			color: '#b91c1c',
			text: '未检测到 msd_lite 配置（目前仅支持 msd_lite，暂不支持 udpxy）。'
		};
	}
	var cfg = sections[0];
	var loglevel = parseInt(cfg.loglevel, 10);
	if (isNaN(loglevel)) loglevel = 0;
	var levelLabel = (LOG_LEVEL_NAMES[loglevel] || '未知') + ' (' + loglevel + ')';
	var precache = parseInt(cfg.precache_size, 10);
	if (isNaN(precache)) precache = 4096;
	var ring = parseInt(cfg.ring_buffer_size, 10);
	if (isNaN(ring)) ring = 4096;

	if (loglevel < 6) {
		return {
			color: '#b91c1c',
			text: 'msd_lite 日志级别当前为「' + levelLabel + '」，必须设为「信息 (Info / 6)」或「调试 (Debug / 7)」才能监听换台事件，请前往「服务 → 组播转换」调整。'
		};
	}
	if (precache < 1536) {
		return {
			color: '#d97706',
			text: '日志级别正常「' + levelLabel + '」，但预缓存大小偏小（' + precache + ' KB），1080p 建议 ≥ 2048 KB，4K 建议 5120 KB（环形缓冲区大小 8192 KB）。'
		};
	}
	return {
		color: '#15803d',
		text: '配置正常（日志级别：' + levelLabel + '，预缓存大小：' + precache + ' KB，环形缓冲区大小：' + ring + ' KB）。'
	};
}

return view.extend({
	load: function() {
		return Promise.all([
			L.resolveDefault(uci.load('msd_lite'), null)
		]);
	},

	render: function() {
		var m, s, o;
		var detectedAddr = detectMsdAddr();
		var msdCheck = checkMsdConfig();

		m = new form.Map('msd_prewarm', '组播预热',
			'配合 msd_lite 使用的 IPTV 邻频预热伴侣：监听播放事件后自动在后台预拉相邻频道，加速无 FCC 地区的换台速度。<br/>' +
			'<b>前置要求</b>：目前仅支持 <code>msd_lite</code>（暂不支持 <code>udpxy</code>），且需将「服务 → 组播转换」的<b>日志级别设为「信息」(Info / 6) 及以上</b>。');

		s = m.section(form.NamedSection, 'main', 'prewarm', '运行状态与基本设置');
		s.anonymous = true;
		s.addremove = false;

		o = s.option(form.DummyValue, '_status', '服务状态');
		o.cfgvalue = function() { return ''; };
		o.renderWidget = function() {
			var el = E('div', { id: 'msd_prewarm_status', class: 'cbi-value-field' }, [
				E('em', {}, '检测中...')
			]);
			poll.add(function() {
				return getServiceStatus().then(function(running) {
					var node = document.getElementById('msd_prewarm_status');
					if (node) {
						node.innerHTML = '';
						node.appendChild(renderStatus(running));
					}
				});
			}, 5);
			return el;
		};

		o = s.option(form.DummyValue, '_msd_check', 'msd_lite 配置检查');
		o.cfgvalue = function() { return ''; };
		o.renderWidget = function() {
			return E('div', { class: 'cbi-value-field' }, [
				E('span', { style: 'color:' + msdCheck.color + ';font-weight:bold;' }, [ msdCheck.text ])
			]);
		};

		o = s.option(form.Flag, 'enabled', '启用服务');
		o.rmempty = false;

		o = s.option(form.Value, 'msd_addr', 'msd_lite 监听地址（可选）',
			'留空将自动从 msd_lite 配置读取' +
			(detectedAddr ? '（当前检测到：<code>' + detectedAddr + '</code>）' : '') +
			'；仅在需要手动指定时填写。');
		o.datatype = 'ipaddrport(1)';
		o.placeholder = detectedAddr || '10.0.0.1:23234';
		o.optional = true;
		o.rmempty = true;

		o = s.option(form.Value, 'm3u_url', 'M3U 播放列表地址',
			'支持 HTTP(S) 链接或路由器本地文件路径；程序将按该列表顺序预热相邻频道。');
		o.placeholder = 'https://raw.githubusercontent.com/qwerttvv/Beijing-IPTV/master/IPTV-Unicom-Multicast.m3u';
		o.rmempty = false;

		o = s.option(form.ListValue, 'trigger', '触发模式',
			'<b>切台后触发</b>：首次打开第一个台不预热，发生换台后再预热相邻频道，平时更省带宽。<br/>' +
			'<b>首播即触发</b>：打开第一个台就立即预热相邻频道，第一次换台也能秒开，但刚看电视就会多占邻频带宽。');
		o.value('on_switch', '切台后触发 (on_switch)');
		o.value('always', '首播即触发 (always)');
		o.default = 'on_switch';

		o = s.option(form.Value, 'before', '向前预热频道数',
			'预热当前频道之前的 N 个频道。');
		o.datatype = 'uinteger';
		o.placeholder = '2';

		o = s.option(form.Value, 'after', '向后预热频道数',
			'预热当前频道之后的 N 个频道。');
		o.datatype = 'uinteger';
		o.placeholder = '2';

		o = s.option(form.Value, 'prewarm_ttl', '停止换台后关闭预热（秒）',
			'连续停止换台超过该时间后，自动停止后台预热流（说明已选好频道在稳定观看）；设为 0 则一直保持预热直到断开。');
		o.datatype = 'uinteger';
		o.placeholder = '30';

		o = s.option(form.Value, 'idle_timeout', '空闲清理时间（秒）',
			'所有播放设备断开超过该时间后停止预热并重置切台历史。');
		o.datatype = 'uinteger';
		o.placeholder = '60';

		o = s.option(form.Value, 'refresh_interval', 'M3U 刷新间隔（秒）',
			'定时重新拉取远程 M3U 列表的间隔（默认 21600 秒 = 6 小时）。');
		o.datatype = 'uinteger';
		o.placeholder = '21600';

		o = s.option(form.Value, 'ignore_ip', '忽略的客户端 IP',
			'逗号分隔。需包含路由器自身地址，避免预热连接触发自身循环。');
		o.placeholder = '10.0.0.1,127.0.0.1';

		o = s.option(form.Value, 'log_file', 'msd_lite 日志文件路径（可选）',
			'留空则自动读取 OpenWrt 系统日志 (logread -f，默认推荐)；仅在自行将 msd_lite 日志重定向到文件时填写该文件路径。');
		o.optional = true;
		o.rmempty = true;

		return m.render();
	}
});
