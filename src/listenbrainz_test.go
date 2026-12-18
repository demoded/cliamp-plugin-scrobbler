package scrobbler

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestListenBrainzPlaybackAndPayload(t *testing.T) {
	f := newFake()
	f.secrets["listenbrainz_token"] = "test-token"
	f.now = 100000
	p := newPlugin(f.call)
	p.cfg = map[string]string{} // ListenBrainz works without Last.fm.
	p.nowPlaying = true
	_, err := p.handle("track.change", json.RawMessage(`{"title":"Artist - Song (Official Video)","artist":"Channel","album":"Album","duration":100}`))
	if err != nil {
		t.Fatal(err)
	}
	step := func(now int64, position float64, status string) {
		f.now = now
		if err := p.onState(track{Position: position, Status: status}); err != nil {
			t.Fatal(err)
		}
	}
	step(100000, 0, "playing")
	step(110000, 10, "playing")
	step(111000, 80, "playing") // Seeking does not count the skipped time.
	step(112000, 80, "paused")
	step(200000, 80, "playing")
	step(239000, 119, "playing")
	step(240000, 120, "playing")
	if len(f.requests) != 0 || len(f.listenBrainzRequests) != 3 { // paused/resumed sends now-playing again
		t.Fatalf("Last.fm: %v; ListenBrainz: %v", f.requests, len(f.listenBrainzRequests))
	}
	for i, req := range f.listenBrainzRequests {
		headers := req["headers"].(map[string]any)
		if headers["Authorization"] != "Token test-token" || headers["Content-Type"] != "application/json" {
			t.Fatalf("headers: %v", headers)
		}
		var payload struct {
			Type    string `json:"listen_type"`
			Payload []struct {
				ListenedAt *int64 `json:"listened_at"`
				Metadata   struct {
					Artist string `json:"artist_name"`
					Track  string `json:"track_name"`
					Album  string `json:"release_name"`
				} `json:"track_metadata"`
			} `json:"payload"`
		}
		if err := json.Unmarshal([]byte(req["body"].(string)), &payload); err != nil {
			t.Fatal(err)
		}
		if len(payload.Payload) != 1 || payload.Payload[0].Metadata.Artist != "Artist" || payload.Payload[0].Metadata.Track != "Song" || payload.Payload[0].Metadata.Album != "Album" {
			t.Fatalf("payload: %+v", payload)
		}
		if i < 2 && (payload.Type != "playing_now" || payload.Payload[0].ListenedAt != nil) {
			t.Fatalf("now playing: %+v", payload)
		}
		if i == 2 && (payload.Type != "single" || payload.Payload[0].ListenedAt == nil || *payload.Payload[0].ListenedAt != 100) {
			t.Fatalf("listen: %+v", payload)
		}
	}
}

func TestListenBrainzIndependentRetry(t *testing.T) {
	f := newFake()
	f.secrets["listenbrainz_token"] = "token"
	f.listenBrainzStatus = 401
	p := newPlugin(f.call)
	p.cfg = map[string]string{"lastfm_api_key": "key"}
	p.current = &session{track: track{Artist: "Artist", Title: "Song", Duration: 100}, started: 100000, listened: 50}
	if err := p.onState(track{Status: "playing"}); err != nil {
		t.Fatal(err)
	}
	if len(f.requests) != 1 || !strings.Contains(string(f.values[listenBrainzQueueKey]), "Song") {
		t.Fatalf("requests=%v queue=%s", f.requests, f.values[listenBrainzQueueKey])
	}
	if err := p.onState(track{Status: "playing"}); err != nil {
		t.Fatal(err)
	}
	if len(f.listenBrainzRequests) != 1 {
		t.Fatal("duplicate submission")
	}
	f.listenBrainzStatus = 200
	if _, err := p.handle("command.retry", nil); err != nil {
		t.Fatal(err)
	}
	if string(f.values[listenBrainzQueueKey]) != "[]" || len(f.requests) != 1 {
		t.Fatalf("retry: queue=%s Last.fm=%v", f.values[listenBrainzQueueKey], f.requests)
	}
}

func TestListenBrainzFourMinuteThreshold(t *testing.T) {
	f := newFake()
	f.secrets["listenbrainz_token"] = "token"
	p := newPlugin(f.call)
	p.current = &session{track: track{Artist: "Artist", Title: "Long song", Duration: 1200}, started: 100000, listened: 239}
	if err := p.onState(track{Status: "playing"}); err != nil {
		t.Fatal(err)
	}
	if len(f.listenBrainzRequests) != 0 {
		t.Fatal("submitted early")
	}
	p.current.listened = 240
	if err := p.onState(track{Status: "playing"}); err != nil {
		t.Fatal(err)
	}
	if len(f.listenBrainzRequests) != 1 {
		t.Fatal("did not submit after four minutes")
	}
}

func TestListenBrainzProceedsWhenLastFMIsOffline(t *testing.T) {
	f := newFake()
	f.secrets["listenbrainz_token"] = "token"
	f.fail = true
	p := newPlugin(f.call)
	p.cfg = map[string]string{"lastfm_api_key": "key"}
	p.current = &session{track: track{Artist: "Artist", Title: "Song", Duration: 100}, started: 100000, listened: 50}
	if err := p.onState(track{Status: "playing"}); err != nil {
		t.Fatal(err)
	}
	if len(f.listenBrainzRequests) != 1 || !strings.Contains(string(f.values["queue"]), "Song") {
		t.Fatalf("ListenBrainz requests=%d Last.fm queue=%s", len(f.listenBrainzRequests), f.values["queue"])
	}
}

func TestListenBrainzCanBeDisabled(t *testing.T) {
	f := newFake()
	f.secrets["listenbrainz_token"] = "token"
	f.values[listenBrainzQueueKey] = json.RawMessage(`[{"artist":"Artist","track":"Song","duration":100,"timestamp":100}]`)
	p := newPlugin(f.call)
	p.cfg = map[string]string{"listenbrainz_enabled": "false"}
	p.current = &session{track: track{Artist: "Artist", Title: "Song", Duration: 100}, started: 100000, listened: 50}
	if err := p.onState(track{Status: "playing"}); err != nil {
		t.Fatal(err)
	}
	if err := p.flushListenBrainz(); err != nil {
		t.Fatal(err)
	}
	if len(f.listenBrainzRequests) != 0 || !strings.Contains(string(f.values[listenBrainzQueueKey]), "Song") {
		t.Fatal("disabled ListenBrainz submitted or removed a listen")
	}
}
