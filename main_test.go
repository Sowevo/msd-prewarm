package main

import (
	"reflect"
	"testing"
)

func makeTestChannels(n int) []Channel {
	chs := make([]Channel, n)
	for i := 0; i < n; i++ {
		chs[i] = Channel{
			Addr: "239.0.0." + string(rune('1'+i)) + ":8000",
			Name: "CH" + string(rune('1'+i)),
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
