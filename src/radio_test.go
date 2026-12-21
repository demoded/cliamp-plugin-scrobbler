package scrobbler

import (
	"encoding/json"
	"fmt"
	"testing"
)

func radioEvent(t *testing.T, p *pluginState, f *fakeHost, now int64, status, title string) {
	t.Helper()
	f.now = now
	data, err := json.Marshal(map[string]any{"status": status, "stream": true, "stream_title": title})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.handle("playback.state", data); err != nil {
		t.Fatal(err)
	}
}

func TestRadioNowPlayingAndTwoMinuteScrobble(t *testing.T) {
	f := newFake()
	f.now = 100000
	f.secrets["listenbrainz_token"] = "brainz"
	f.secrets["librefm_session_key"] = "libre"
	p := newPlugin(f.call)
	p.cfg = map[string]string{"lastfm_api_key": "key", "librefm_enabled": "true"}
	if _, err := p.handle("track.change", json.RawMessage(`{"title":"Station","artist":"Radio","path":"https://radio.example/stream","stream":true}`)); err != nil {
		t.Fatal(err)
	}
	radioEvent(t, p, f, 100000, "playing", "Artist - Song")
	if len(f.requests) != 1 || f.requests[0].Get("method") != "track.updateNowPlaying" || len(f.listenBrainzRequests) != 1 || len(f.libreRequests) != 1 {
		t.Fatal("now-playing not sent to all configured services")
	}
	if f.requests[0].Get("duration") != "" {
		t.Fatal("unknown duration sent to Last.fm")
	}
	for second := 1; second < 120; second++ {
		radioEvent(t, p, f, 100000+int64(second)*1000, "playing", "Artist - Song")
	}
	if len(f.requests) != 1 {
		t.Fatal("scrobbled before two minutes")
	}
	radioEvent(t, p, f, 220000, "playing", "Artist - Song")
	if len(f.requests) != 2 || f.requests[1].Get("method") != "track.scrobble" || f.requests[1].Get("artist") != "Artist" || f.requests[1].Get("track") != "Song" || f.requests[1].Get("timestamp") != "100" || f.requests[1].Get("duration") != "" {
		t.Fatalf("Last.fm requests: %v", f.requests)
	}
	if len(f.listenBrainzRequests) != 2 || len(f.libreRequests) != 2 {
		t.Fatalf("ListenBrainz=%d Libre.fm=%d", len(f.listenBrainzRequests), len(f.libreRequests))
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(fmt.Sprint(f.listenBrainzRequests[1]["body"])), &payload); err != nil {
		t.Fatal(err)
	}
	if payload["listen_type"] != "single" {
		t.Fatalf("payload: %v", payload)
	}
	for second := 121; second <= 130; second++ {
		radioEvent(t, p, f, 100000+int64(second)*1000, "playing", "Artist - Song")
	}
	if len(f.requests) != 2 || len(f.listenBrainzRequests) != 2 || len(f.libreRequests) != 2 {
		t.Fatal("duplicate listen")
	}
}

func TestRadioSongChangesAndPause(t *testing.T) {
	f := newFake()
	f.now = 100000
	p := newPlugin(f.call)
	p.cfg = map[string]string{"lastfm_api_key": "key"}
	if _, err := p.handle("track.change", json.RawMessage(`{"title":"Station","path":"https://radio.example/","stream":true}`)); err != nil {
		t.Fatal(err)
	}
	radioEvent(t, p, f, 100000, "playing", "A - One")
	for second := 1; second <= 40; second++ {
		radioEvent(t, p, f, 100000+int64(second)*1000, "playing", "A - One")
	}
	radioEvent(t, p, f, 141000, "paused", "A - One")
	radioEvent(t, p, f, 201000, "playing", "A - One")
	for second := 1; second <= 79; second++ {
		radioEvent(t, p, f, 201000+int64(second)*1000, "playing", "A - One")
	}
	for _, request := range f.requests {
		if request.Get("method") == "track.scrobble" {
			t.Fatal("counted paused time")
		}
	}
	radioEvent(t, p, f, 281000, "playing", "A - One")
	radioEvent(t, p, f, 282000, "playing", "B - Two")
	for second := 1; second <= 120; second++ {
		radioEvent(t, p, f, 282000+int64(second)*1000, "playing", "B - Two")
	}
	var scrobbles []string
	for _, request := range f.requests {
		if request.Get("method") == "track.scrobble" {
			scrobbles = append(scrobbles, request.Get("artist")+" - "+request.Get("track"))
		}
	}
	if len(scrobbles) != 2 || scrobbles[0] != "A - One" || scrobbles[1] != "B - Two" {
		t.Fatalf("scrobbles=%v", scrobbles)
	}
}

func TestRadioIgnoresInvalidMetadataAndFiniteStreams(t *testing.T) {
	f := newFake()
	f.now = 100000
	p := newPlugin(f.call)
	p.cfg = map[string]string{"lastfm_api_key": "key"}
	if _, err := p.handle("track.change", json.RawMessage(`{"title":"Station","stream":true}`)); err != nil {
		t.Fatal(err)
	}
	radioEvent(t, p, f, 100000, "playing", "Station promotional message")
	radioEvent(t, p, f, 101000, "playing", "Artist - ")
	if len(f.requests) != 0 || p.current != nil {
		t.Fatal("invalid radio metadata was tracked")
	}
	if _, err := p.handle("track.change", json.RawMessage(`{"artist":"Artist","title":"Song","stream":true,"duration":100}`)); err != nil {
		t.Fatal(err)
	}
	if p.radioStation != nil || p.current.radio {
		t.Fatal("finite stream treated as radio")
	}
}

func TestRadioDisabledAndFailedSubmissionIsolation(t *testing.T) {
	f := newFake()
	f.now = 100000
	f.secrets["listenbrainz_token"] = "brainz"
	f.fail = true
	p := newPlugin(f.call)
	p.cfg = map[string]string{"lastfm_api_key": "key"}
	p.radioEnabled = false
	if _, err := p.handle("track.change", json.RawMessage(`{"title":"Station","stream":true}`)); err != nil {
		t.Fatal(err)
	}
	radioEvent(t, p, f, 100000, "playing", "Artist - Song")
	if len(f.requests) != 0 || len(f.listenBrainzRequests) != 0 {
		t.Fatal("disabled radio sent a request")
	}
	p.radioEnabled = true
	if _, err := p.handle("track.change", json.RawMessage(`{"title":"Station","stream":true}`)); err != nil {
		t.Fatal(err)
	}
	radioEvent(t, p, f, 100000, "playing", "Artist - Song")
	for second := 1; second <= 120; second++ {
		radioEvent(t, p, f, 100000+int64(second)*1000, "playing", "Artist - Song")
	}
	var queue []scrobble
	if err := json.Unmarshal(f.values["queue"], &queue); err != nil || len(queue) != 1 || queue[0].Track != "Song" {
		t.Fatalf("Last.fm queue=%s err=%v", f.values["queue"], err)
	}
	if len(f.listenBrainzRequests) != 2 {
		t.Fatalf("ListenBrainz requests=%d", len(f.listenBrainzRequests))
	}
}

func TestRadioSetupDefaultAndToggle(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  bool
	}{
		{"", true},
		{"true", true},
		{"false", false},
	} {
		t.Run(fmt.Sprintf("value=%q", tc.value), func(t *testing.T) {
			f := newFake()
			f.configValues = map[string]string{"radio_enabled": tc.value}
			p := newPlugin(f.call)
			if _, err := p.handle("app.start", nil); err != nil {
				t.Fatal(err)
			}
			if p.radioEnabled != tc.want {
				t.Fatalf("radio enabled = %v, want %v", p.radioEnabled, tc.want)
			}
		})
	}
}
