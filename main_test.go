package main

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"
)

func makeTestChannels(n int) []Channel {
	chs := make([]Channel, n)
	for i := 0; i < n; i++ {
		chs[i] = Channel{
			Addr: fmt.Sprintf("239.0.0.%d:8000", i+1),
			Name: fmt.Sprintf("CH%d", i+1),
		}
	}
	return chs
}

func channelNames(chs []Channel) []string {
	names := make([]string, len(chs))
	for i, ch := range chs {
		names[i] = ch.Name
	}
	return names
}

func TestPlaylistWindowWrapAround(t *testing.T) {
	p := &Playlist{}
	chs := makeTestChannels(5)
	p.Set(chs)

	tests := []struct {
		name    string
		addr    string
		before  int
		after   int
		exclude map[string]bool
		want    []string
		wantIdx int
		wantOK  bool
	}{
		{
			name:    "middle",
			addr:    chs[2].Addr,
			before:  2,
			after:   2,
			want:    []string{"CH1", "CH2", "CH4", "CH5"},
			wantIdx: 2,
			wantOK:  true,
		},
		{
			name:    "first wraps to end",
			addr:    chs[0].Addr,
			before:  2,
			after:   2,
			want:    []string{"CH4", "CH5", "CH2", "CH3"},
			wantIdx: 0,
			wantOK:  true,
		},
		{
			name:    "last wraps to start",
			addr:    chs[4].Addr,
			before:  2,
			after:   2,
			want:    []string{"CH3", "CH4", "CH1", "CH2"},
			wantIdx: 4,
			wantOK:  true,
		},
		{
			name:    "exclude skips active channel",
			addr:    chs[0].Addr,
			before:  2,
			after:   2,
			exclude: map[string]bool{chs[4].Addr: true},
			want:    []string{"CH4", "CH2", "CH3"},
			wantIdx: 0,
			wantOK:  true,
		},
		{
			name:    "not found",
			addr:    "239.9.9.9:8000",
			before:  2,
			after:   2,
			want:    nil,
			wantIdx: -1,
			wantOK:  false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, idx, ok := p.Window(tc.addr, tc.before, tc.after, tc.exclude)
			if ok != tc.wantOK || idx != tc.wantIdx {
				t.Fatalf("got (idx=%d, ok=%v), want (idx=%d, ok=%v)", idx, ok, tc.wantIdx, tc.wantOK)
			}
			var gotNames []string
			if len(got) > 0 {
				gotNames = channelNames(got)
			}
			if !reflect.DeepEqual(gotNames, tc.want) {
				t.Fatalf("got %v, want %v", gotNames, tc.want)
			}
		})
	}
}

func TestPlaylistWindowSmallLists(t *testing.T) {
	t.Run("3 channels deduplicated", func(t *testing.T) {
		p := &Playlist{}
		chs := makeTestChannels(3)
		p.Set(chs)

		got, idx, ok := p.Window(chs[0].Addr, 2, 2, nil)
		if !ok || idx != 0 {
			t.Fatalf("got (idx=%d, ok=%v), want (0, true)", idx, ok)
		}
		want := []string{"CH2", "CH3"}
		if gotNames := channelNames(got); !reflect.DeepEqual(gotNames, want) {
			t.Fatalf("got %v, want %v", gotNames, want)
		}
	})

	t.Run("single channel", func(t *testing.T) {
		p := &Playlist{}
		chs := makeTestChannels(1)
		p.Set(chs)

		got, idx, ok := p.Window(chs[0].Addr, 2, 2, nil)
		if !ok || idx != 0 {
			t.Fatalf("got (idx=%d, ok=%v), want (0, true)", idx, ok)
		}
		if len(got) != 0 {
			t.Fatalf("expected 0 neighbors, got %v", channelNames(got))
		}
	})
}

func TestPlaylistCircularDistance(t *testing.T) {
	p := &Playlist{}
	chs := makeTestChannels(10)
	p.Set(chs)

	cases := []struct {
		a, b int
		want int
	}{
		{0, 0, 0},
		{0, 1, 1},
		{0, 2, 2},
		{0, 9, 1},
		{0, 8, 2},
		{1, 8, 3},
	}
	for _, tc := range cases {
		d, ok := p.CircularDistance(chs[tc.a].Addr, chs[tc.b].Addr)
		if !ok || d != tc.want {
			t.Fatalf("CircularDistance(%d, %d) = (%d, %v), want (%d, true)", tc.a, tc.b, d, ok, tc.want)
		}
	}
}

func attachLine(addr, clientIP string, port int) string {
	return fmt.Sprintf("daemon.info msd_lite: /rtp/%s@eth0 - %s:%d: attached, total=1", addr, clientIP, port)
}

func detachLine(addr, clientIP string, port int) string {
	return fmt.Sprintf("daemon.info msd_lite: /rtp/%s@eth0 - %s:%d: detached, total=0", addr, clientIP, port)
}

func TestPreviewGuardBehavior(t *testing.T) {
	p := &Playlist{}
	chs := makeTestChannels(10)
	p.Set(chs)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	now := time.Date(2026, 12, 25, 22, 0, 0, 0, time.UTC)
	coord := NewCoordinator(ctx, "127.0.0.1:1", p, 2, 2, "on_switch", 0, 0, nil, false)
	coord.nowFunc = func() time.Time { return now }
	defer coord.StopAll()

	workerCount := func() int {
		coord.mu.Lock()
		defer coord.mu.Unlock()
		return len(coord.workers)
	}

	// Initial tune: on_switch does not prewarm yet
	coord.HandleLine(attachLine(chs[0].Addr, "10.0.0.229", 50001))
	if workerCount() != 0 {
		t.Fatalf("expected 0 workers on initial tune, got %d", workerCount())
	}

	// Normal seamless switch with brief 2-connection overlap (CH1 -> CH2) should prewarm
	coord.HandleLine(attachLine(chs[1].Addr, "10.0.0.229", 50002))
	if workerCount() != 4 {
		t.Fatalf("expected 4 workers on adjacent switch, got %d", workerCount())
	}
	coord.HandleLine(detachLine(chs[0].Addr, "10.0.0.229", 50001))

	// First non-adjacent jump (CH2 -> CH7, dist=5): streak=1, still prewarms
	now = now.Add(2 * time.Second)
	coord.HandleLine(detachLine(chs[1].Addr, "10.0.0.229", 50002))
	coord.HandleLine(attachLine(chs[6].Addr, "10.0.0.229", 50003))
	if workerCount() != 4 {
		t.Fatalf("expected 4 workers on single jump, got %d", workerCount())
	}

	// Second consecutive non-adjacent jump within 15s (CH7 -> CH1, dist=4): streak=2 -> paused!
	now = now.Add(3 * time.Second)
	coord.HandleLine(detachLine(chs[6].Addr, "10.0.0.229", 50003))
	coord.HandleLine(attachLine(chs[0].Addr, "10.0.0.229", 50004))
	if workerCount() != 0 {
		t.Fatalf("expected 0 workers after 2nd non-adjacent jump, got %d", workerCount())
	}

	// Adjacent switch (CH1 -> CH10, circular dist=1): resets streak and resumes prewarming
	now = now.Add(2 * time.Second)
	coord.HandleLine(detachLine(chs[0].Addr, "10.0.0.229", 50004))
	coord.HandleLine(attachLine(chs[9].Addr, "10.0.0.229", 50005))
	if workerCount() != 4 {
		t.Fatalf("expected 4 workers to resume on adjacent wrap switch, got %d", workerCount())
	}

	// Jump after >15s gap resets streak to 1 instead of triggering guard
	now = now.Add(20 * time.Second)
	coord.HandleLine(detachLine(chs[9].Addr, "10.0.0.229", 50005))
	coord.HandleLine(attachLine(chs[4].Addr, "10.0.0.229", 50006))
	if workerCount() != 4 {
		t.Fatalf("expected 4 workers after >15s gap, got %d", workerCount())
	}

	// 3 concurrent channels from same client IP triggers guard even on adjacent indices
	coord.HandleLine(attachLine(chs[5].Addr, "10.0.0.229", 50007))
	coord.HandleLine(attachLine(chs[6].Addr, "10.0.0.229", 50008))
	if workerCount() != 0 {
		t.Fatalf("expected 0 workers on 3 concurrent channels, got %d", workerCount())
	}
}
