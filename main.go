package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

type Channel struct {
	Addr string // ip:port
	Name string
}

type Playlist struct {
	mu       sync.RWMutex
	channels []Channel
	index    map[string]int
}

func (p *Playlist) Set(channels []Channel) {
	idx := make(map[string]int, len(channels))
	for i, ch := range channels {
		idx[ch.Addr] = i
	}
	p.mu.Lock()
	p.channels = channels
	p.index = idx
	p.mu.Unlock()
}

func (p *Playlist) Window(addr string, before, after int, exclude map[string]bool) ([]Channel, int, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	n := len(p.channels)
	i, ok := p.index[addr]
	if !ok || n == 0 {
		return nil, -1, false
	}
	seen := make(map[string]bool, before+after)
	var res []Channel
	for d := -before; d <= after; d++ {
		if d == 0 {
			continue
		}
		j := ((i + d) % n + n) % n
		ch := p.channels[j]
		if ch.Addr == addr || exclude[ch.Addr] || seen[ch.Addr] {
			continue
		}
		seen[ch.Addr] = true
		res = append(res, ch)
	}
	return res, i, true
}

func (p *Playlist) CircularDistance(addrA, addrB string) (int, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	n := len(p.channels)
	a, okA := p.index[addrA]
	b, okB := p.index[addrB]
	if !okA || !okB || n == 0 {
		return 0, false
	}
	d := a - b
	if d < 0 {
		d = -d
	}
	if n-d < d {
		d = n - d
	}
	return d, true
}

func (p *Playlist) NameOf(addr string) string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if i, ok := p.index[addr]; ok && p.channels[i].Name != "" {
		return p.channels[i].Name
	}
	return addr
}

func (p *Playlist) Len() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return len(p.channels)
}

var addrInLineRe = regexp.MustCompile(`(?:rtp|udp)://([0-9]+\.[0-9]+\.[0-9]+\.[0-9]+:[0-9]+)|/(?:rtp|udp)/([0-9]+\.[0-9]+\.[0-9]+\.[0-9]+:[0-9]+)`)

func parseM3U(content string) []Channel {
	var channels []Channel
	seen := make(map[string]bool)
	lastName := ""

	scanner := bufio.NewScanner(strings.NewReader(content))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#EXTINF") {
			if idx := strings.LastIndex(line, ","); idx >= 0 && idx+1 < len(line) {
				lastName = strings.TrimSpace(line[idx+1:])
			}
			continue
		}
		if strings.HasPrefix(line, "#") {
			continue
		}
		m := addrInLineRe.FindStringSubmatch(line)
		if m != nil {
			addr := m[1]
			if addr == "" {
				addr = m[2]
			}
			if addr != "" && !seen[addr] {
				seen[addr] = true
				channels = append(channels, Channel{Addr: addr, Name: lastName})
			}
		}
		lastName = ""
	}
	return channels
}

func loadM3U(ctx context.Context, source, cachePath string) ([]Channel, string, error) {
	var raw string
	var from string

	if strings.HasPrefix(source, "http://") || strings.HasPrefix(source, "https://") {
		reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, source, nil)
		if err != nil {
			return nil, "", err
		}
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			defer resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				b, rerr := io.ReadAll(resp.Body)
				if rerr == nil && len(b) > 0 {
					raw = string(b)
					from = "url"
					if cachePath != "" {
						_ = os.WriteFile(cachePath, b, 0644)
					}
				} else if rerr != nil {
					err = rerr
				} else {
					err = errors.New("empty M3U response")
				}
			} else {
				err = fmt.Errorf("HTTP %d", resp.StatusCode)
			}
		}
		if raw == "" && cachePath != "" {
			if b, rerr := os.ReadFile(cachePath); rerr == nil && len(b) > 0 {
				raw = string(b)
				from = "cache(" + err.Error() + ")"
			} else {
				return nil, "", fmt.Errorf("fetch M3U failed (%v) and cache unavailable", err)
			}
		} else if raw == "" {
			return nil, "", err
		}
	} else {
		b, err := os.ReadFile(source)
		if err != nil {
			return nil, "", err
		}
		raw = string(b)
		from = "file"
	}

	channels := parseM3U(raw)
	if len(channels) == 0 {
		return nil, "", errors.New("parsed 0 multicast channels from M3U")
	}
	return channels, from, nil
}

const (
	previewAdjMaxDist   = 2
	previewJumpWindow   = 15 * time.Second
	previewJumpMaxCount = 2
	previewMaxConcCh    = 3
)

type worker struct {
	cancel context.CancelFunc
}

type Coordinator struct {
	mu          sync.Mutex
	rootCtx     context.Context
	msdAddr     string
	playlist    *Playlist
	before      int
	after       int
	trigger     string
	prewarmTTL  time.Duration
	idleTimeout time.Duration
	ignoreIPs   map[string]bool
	verbose     bool

	realConns    map[string]string    // "ip:port" -> "mcast:port"
	lastChannel  map[string]string    // "ip" -> "mcast:port"
	jumpStreak   map[string]int       // "ip" -> consecutive non-adjacent jumps
	lastSwitchAt map[string]time.Time // "ip" -> time of last switch
	workers      map[string]worker    // "mcast:port" -> cancel
	ttlTimer     *time.Timer
	idleTimer    *time.Timer
	httpClient   *http.Client
	nowFunc      func() time.Time
}

func NewCoordinator(
	rootCtx context.Context,
	msdAddr string,
	playlist *Playlist,
	before, after int,
	trigger string,
	prewarmTTL, idleTimeout time.Duration,
	ignoreIPs map[string]bool,
	verbose bool,
) *Coordinator {
	return &Coordinator{
		rootCtx:      rootCtx,
		msdAddr:      msdAddr,
		playlist:     playlist,
		before:       before,
		after:        after,
		trigger:      trigger,
		prewarmTTL:   prewarmTTL,
		idleTimeout:  idleTimeout,
		ignoreIPs:    ignoreIPs,
		verbose:      verbose,
		realConns:    make(map[string]string),
		lastChannel:  make(map[string]string),
		jumpStreak:   make(map[string]int),
		lastSwitchAt: make(map[string]time.Time),
		workers:      make(map[string]worker),
		httpClient:   &http.Client{},
		nowFunc:      time.Now,
	}
}

var logLineRe = regexp.MustCompile(`/(?:udp|rtp)/([0-9]+\.[0-9]+\.[0-9]+\.[0-9]+:[0-9]+)@[^ ]+ - ([0-9]+\.[0-9]+\.[0-9]+\.[0-9]+):([0-9]+): (attached|deattached|detached),`)

func (c *Coordinator) HandleLine(line string) {
	m := logLineRe.FindStringSubmatch(line)
	if m == nil {
		return
	}
	mcastAddr, clientIP, clientPort, action := m[1], m[2], m[3], m[4]
	if c.ignoreIPs[clientIP] {
		return
	}
	connKey := clientIP + ":" + clientPort

	c.mu.Lock()
	defer c.mu.Unlock()

	if action == "attached" {
		if c.idleTimer != nil {
			c.idleTimer.Stop()
			c.idleTimer = nil
		}
		c.realConns[connKey] = mcastAddr
		prev := c.lastChannel[clientIP]
		isSwitch := prev != "" && prev != mcastAddr
		c.lastChannel[clientIP] = mcastAddr

		// If the newly tuned channel was being pre-warmed, keep or let msd_lite share it,
		// or cancel its pre-warm worker since a real client is now holding it.
		if w, ok := c.workers[mcastAddr]; ok {
			w.cancel()
			delete(c.workers, mcastAddr)
		}

		if conc := c.clientActiveChannelsLocked(clientIP); conc >= previewMaxConcCh {
			log.Printf("[preview-guard] client=%s concurrent=%d -> pausing prewarm", clientIP, conc)
			c.stopAllWorkersLocked()
			return
		}

		if isSwitch {
			now := c.nowFunc()
			dist, ok := c.playlist.CircularDistance(prev, mcastAddr)
			if ok && dist <= previewAdjMaxDist {
				c.jumpStreak[clientIP] = 0
			} else if ok {
				if last, hasLast := c.lastSwitchAt[clientIP]; hasLast && now.Sub(last) <= previewJumpWindow {
					c.jumpStreak[clientIP]++
				} else {
					c.jumpStreak[clientIP] = 1
				}
			}
			c.lastSwitchAt[clientIP] = now
			if c.jumpStreak[clientIP] >= previewJumpMaxCount {
				log.Printf("[preview-guard] client=%s non-adjacent jump streak=%d (dist=%d) -> pausing prewarm",
					clientIP, c.jumpStreak[clientIP], dist)
				c.stopAllWorkersLocked()
				return
			}
		}

		if c.trigger == "always" || isSwitch {
			c.reconcileWindowLocked(mcastAddr, isSwitch, clientIP)
			c.resetTTLTimerLocked()
		} else if c.verbose {
			log.Printf("[initial] client=%s ch=%s (%s), trigger=%s -> skip prewarm",
				clientIP, c.playlist.NameOf(mcastAddr), mcastAddr, c.trigger)
		}
		return
	}

	// deattached / detached
	delete(c.realConns, connKey)
	if c.verbose {
		log.Printf("[detach] client=%s ch=%s (%s), active_real=%d",
			connKey, c.playlist.NameOf(mcastAddr), mcastAddr, len(c.realConns))
	}
	if len(c.realConns) == 0 && c.idleTimeout > 0 {
		c.resetIdleTimerLocked()
	}
}

func (c *Coordinator) reconcileWindowLocked(currentAddr string, isSwitch bool, clientIP string) {
	exclude := make(map[string]bool)
	for connKey, ch := range c.realConns {
		if !strings.HasPrefix(connKey, clientIP+":") {
			exclude[ch] = true
		}
	}

	targets, idx, ok := c.playlist.Window(currentAddr, c.before, c.after, exclude)
	if !ok {
		if c.verbose {
			log.Printf("[switch] client=%s addr=%s not in M3U (total=%d)", clientIP, currentAddr, c.playlist.Len())
		}
		return
	}

	targetSet := make(map[string]Channel, len(targets))
	for _, ch := range targets {
		targetSet[ch.Addr] = ch
	}

	for addr, w := range c.workers {
		if _, keep := targetSet[addr]; !keep {
			w.cancel()
			delete(c.workers, addr)
		}
	}

	var names []string
	for _, ch := range targets {
		if _, running := c.workers[ch.Addr]; !running {
			ctx, cancel := context.WithCancel(c.rootCtx)
			c.workers[ch.Addr] = worker{cancel: cancel}
			go c.runPrewarm(ctx, ch)
		}
		names = append(names, fmt.Sprintf("%s(%s)", ch.Name, ch.Addr))
	}

	kind := "tune"
	if isSwitch {
		kind = "switch"
	}
	log.Printf("[%s] client=%s -> #%d %s (%s) | prewarming %d: %s",
		kind, clientIP, idx+1, c.playlist.NameOf(currentAddr), currentAddr, len(targets), strings.Join(names, ", "))
}

func (c *Coordinator) resetTTLTimerLocked() {
	if c.ttlTimer != nil {
		c.ttlTimer.Stop()
		c.ttlTimer = nil
	}
	if c.prewarmTTL <= 0 {
		return
	}
	ttl := c.prewarmTTL
	c.ttlTimer = time.AfterFunc(ttl, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if len(c.workers) > 0 {
			log.Printf("[ttl] settled for %s -> stopping %d prewarm streams", ttl, len(c.workers))
			c.stopAllWorkersLocked()
		}
	})
}

func (c *Coordinator) resetIdleTimerLocked() {
	if c.idleTimer != nil {
		c.idleTimer.Stop()
	}
	idle := c.idleTimeout
	c.idleTimer = time.AfterFunc(idle, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if len(c.realConns) == 0 {
			if len(c.workers) > 0 {
				log.Printf("[idle] no real clients for %s -> stopping %d prewarm streams", idle, len(c.workers))
				c.stopAllWorkersLocked()
			}
			c.lastChannel = make(map[string]string)
			c.jumpStreak = make(map[string]int)
			c.lastSwitchAt = make(map[string]time.Time)
		}
	})
}

func (c *Coordinator) clientActiveChannelsLocked(clientIP string) int {
	prefix := clientIP + ":"
	chans := make(map[string]bool)
	for connKey, ch := range c.realConns {
		if strings.HasPrefix(connKey, prefix) {
			chans[ch] = true
		}
	}
	return len(chans)
}

func (c *Coordinator) stopAllWorkersLocked() {
	for addr, w := range c.workers {
		w.cancel()
		delete(c.workers, addr)
	}
}

func (c *Coordinator) StopAll() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ttlTimer != nil {
		c.ttlTimer.Stop()
		c.ttlTimer = nil
	}
	if c.idleTimer != nil {
		c.idleTimer.Stop()
		c.idleTimer = nil
	}
	c.stopAllWorkersLocked()
}

func (c *Coordinator) runPrewarm(ctx context.Context, ch Channel) {
	url := fmt.Sprintf("http://%s/rtp/%s", c.msdAddr, ch.Addr)
	for {
		if ctx.Err() != nil {
			return
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return
		}
		resp, err := c.httpClient.Do(req)
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
		} else if ctx.Err() == nil && c.verbose {
			log.Printf("[worker] %s (%s) err: %v", ch.Name, ch.Addr, err)
		}

		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}

func tailLogread(ctx context.Context, onLine func(string)) {
	for {
		if ctx.Err() != nil {
			return
		}
		cmd := exec.CommandContext(ctx, "logread", "-f")
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			log.Printf("logread pipe error: %v", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
				continue
			}
		}
		if err := cmd.Start(); err != nil {
			log.Printf("logread start error: %v", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
				continue
			}
		}
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 64*1024), 512*1024)
		for scanner.Scan() {
			onLine(scanner.Text())
		}
		_ = cmd.Wait()
		if ctx.Err() != nil {
			return
		}
		log.Printf("logread -f exited, restarting in 2s...")
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}

func tailFile(ctx context.Context, path string, onLine func(string)) {
	var offset int64
	if st, err := os.Stat(path); err == nil {
		offset = st.Size()
	}

	var partial string
	for {
		if ctx.Err() != nil {
			return
		}
		f, err := os.Open(path)
		if err != nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(500 * time.Millisecond):
				continue
			}
		}
		if st, err := f.Stat(); err == nil && st.Size() < offset {
			offset = 0
			partial = ""
		}
		_, _ = f.Seek(offset, io.SeekStart)
		buf := make([]byte, 32*1024)
		for {
			if ctx.Err() != nil {
				_ = f.Close()
				return
			}
			n, rerr := f.Read(buf)
			if n > 0 {
				offset += int64(n)
				data := partial + string(buf[:n])
				lines := strings.Split(data, "\n")
				partial = lines[len(lines)-1]
				for _, l := range lines[:len(lines)-1] {
					onLine(strings.TrimRight(l, "\r"))
				}
			}
			if rerr == io.EOF {
				if st, serr := os.Stat(path); serr == nil && st.Size() < offset {
					break // truncated or rotated
				}
				select {
				case <-ctx.Done():
					_ = f.Close()
					return
				case <-time.After(150 * time.Millisecond):
				}
				continue
			}
			if rerr != nil {
				break
			}
		}
		_ = f.Close()
		select {
		case <-ctx.Done():
			return
		case <-time.After(300 * time.Millisecond):
		}
	}
}

func main() {
	log.SetOutput(os.Stdout)
	log.SetFlags(0)

	msdAddr := flag.String("msd-addr", "10.0.0.1:23234", "msd_lite HTTP listen address")
	m3uURL := flag.String("m3u-url", "https://raw.githubusercontent.com/qwerttvv/Beijing-IPTV/master/IPTV-Unicom-Multicast.m3u", "M3U playlist URL or local file path")
	m3uCache := flag.String("m3u-cache", "/tmp/msd-prewarm.m3u", "local fallback cache path for M3U")
	refresh := flag.Duration("refresh", 6*time.Hour, "M3U refresh interval")
	before := flag.Int("before", 2, "number of channels before current to pre-warm")
	after := flag.Int("after", 2, "number of channels after current to pre-warm")
	trigger := flag.String("trigger", "on_switch", "pre-warm trigger mode: on_switch or always")
	prewarmTTL := flag.Duration("prewarm-ttl", 30*time.Second, "stop pre-warm after staying on one channel (0 disables)")
	idleTimeout := flag.Duration("idle", 60*time.Second, "stop pre-warm after all real clients disconnect")
	ignoreIPStr := flag.String("ignore-ip", "10.0.0.1,127.0.0.1", "comma-separated client IPs to ignore")
	logFile := flag.String("log-file", "", "log file path to tail (empty = use logread -f)")
	verbose := flag.Bool("v", false, "verbose logging")
	flag.Parse()

	if *trigger != "on_switch" && *trigger != "always" {
		log.Fatalf("invalid -trigger %q: must be 'on_switch' or 'always'", *trigger)
	}

	ignoreIPs := make(map[string]bool)
	for _, s := range strings.Split(*ignoreIPStr, ",") {
		if ip := strings.TrimSpace(s); ip != "" {
			ignoreIPs[ip] = true
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	playlist := &Playlist{}
	channels, from, err := loadM3U(ctx, *m3uURL, *m3uCache)
	if err != nil {
		log.Fatalf("failed to load M3U: %v", err)
	}
	playlist.Set(channels)
	log.Printf("loaded %d channels from %s (trigger=%s window=-%d/+%d ttl=%s idle=%s)",
		len(channels), from, *trigger, *before, *after, *prewarmTTL, *idleTimeout)

	if *refresh > 0 && (strings.HasPrefix(*m3uURL, "http://") || strings.HasPrefix(*m3uURL, "https://")) {
		go func() {
			ticker := time.NewTicker(*refresh)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					if chs, src, rerr := loadM3U(ctx, *m3uURL, *m3uCache); rerr == nil {
						playlist.Set(chs)
						log.Printf("refreshed %d channels from %s", len(chs), src)
					} else {
						log.Printf("M3U refresh failed: %v", rerr)
					}
				}
			}
		}()
	}

	coord := NewCoordinator(ctx, *msdAddr, playlist, *before, *after, *trigger, *prewarmTTL, *idleTimeout, ignoreIPs, *verbose)
	defer coord.StopAll()

	if *logFile != "" {
		log.Printf("tailing log file: %s", *logFile)
		tailFile(ctx, *logFile, coord.HandleLine)
	} else {
		log.Printf("tailing OpenWrt syslog via logread -f")
		tailLogread(ctx, coord.HandleLine)
	}
}
