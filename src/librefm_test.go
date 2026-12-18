package scrobbler

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"
)

func TestLibreFMAuthorization(t *testing.T) {
	f := newFake()
	p := newPlugin(f.call)
	result, err := p.handle("command.librefm-auth-start", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result.(string), "https://libre.fm/api/auth/?") || f.secrets["librefm_auth_token"] != "libre-token" {
		t.Fatalf("start: %v", result)
	}
	if _, err := p.handle("command.librefm-auth-finish", nil); err != nil {
		t.Fatal(err)
	}
	if f.secrets["librefm_session_key"] != "libre-session" || f.secrets["librefm_username"] != "libre-user" || f.secrets["librefm_auth_token"] != "" {
		t.Fatal("Libre.fm session not saved")
	}
	if f.secrets["session_key"] != "session" {
		t.Fatal("Last.fm session changed")
	}
	for _, form := range f.libreRequests {
		assertLibreSignature(t, form)
	}
}

func assertLibreSignature(t *testing.T, form url.Values) {
	t.Helper()
	params := map[string]string{}
	for k := range form {
		params[k] = form.Get(k)
	}
	if form.Get("api_key") != libreFMKey || form.Get("api_sig") != signature(params, libreFMSecret) {
		t.Fatal("invalid Libre.fm request signature")
	}
}

func TestLibreFMPlaybackAndRetryIsolation(t *testing.T) {
	f := newFake()
	f.now = 100000
	f.secrets["librefm_session_key"] = "libre-session"
	f.secrets["listenbrainz_token"] = "brainz-token"
	f.libreFail = true
	p := newPlugin(f.call)
	p.cfg = map[string]string{"lastfm_api_key": "key", "librefm_enabled": "true"}
	p.nowPlaying = true
	if _, err := p.handle("track.change", json.RawMessage(`{"title":"Artist - Song (Official Video)","artist":"Channel","duration":100}`)); err != nil {
		t.Fatal(err)
	}
	for _, event := range []struct {
		now    int64
		pos    float64
		status string
	}{{100000, 0, "playing"}, {110000, 10, "playing"}, {111000, 80, "playing"}, {112000, 80, "paused"}, {200000, 80, "playing"}, {239000, 119, "playing"}} {
		f.now = event.now
		if err := p.onState(track{Position: event.pos, Status: event.status}); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.requests) < 2 || len(f.listenBrainzRequests) < 2 || !strings.Contains(string(f.values[libreFMQueueKey]), "Song") {
		t.Fatalf("queues or requests missing: Last.fm=%d ListenBrainz=%d Libre=%s", len(f.requests), len(f.listenBrainzRequests), f.values[libreFMQueueKey])
	}
	f.libreFail = false
	if _, err := p.handle("command.retry", nil); err != nil {
		t.Fatal(err)
	}
	request := f.libreRequests[len(f.libreRequests)-1]
	if request.Get("method") != "track.scrobble" || request.Get("artist") != "Artist" || request.Get("track") != "Song" || request.Get("timestamp") != "100" || request.Get("sk") != "libre-session" {
		t.Fatalf("request: %v", request)
	}
	assertLibreSignature(t, request)
	if string(f.values[libreFMQueueKey]) != "[]" {
		t.Fatal("retry did not remove accepted listen")
	}
}

func TestLibreFMDisabledAndAccountSwitch(t *testing.T) {
	f := newFake()
	f.secrets["librefm_session_key"] = "old-session"
	f.secrets["librefm_username"] = "old-user"
	f.secrets["librefm_auth_token"] = "token"
	f.values[libreFMQueueKey] = json.RawMessage(`[{"artist":"Artist","track":"Song","duration":100,"timestamp":100}]`)
	p := newPlugin(f.call)
	p.cfg = map[string]string{"librefm_enabled": "false"}
	if err := p.flushLibreFM(); err != nil || len(f.libreRequests) != 0 {
		t.Fatalf("disabled retry: %v", err)
	}
	if _, err := p.libreFMAuthFinish(); err == nil {
		t.Fatal("account change accepted with queued listens")
	}
	if f.secrets["librefm_session_key"] != "old-session" || f.secrets["librefm_username"] != "old-user" {
		t.Fatal("existing account was changed")
	}
}

func TestLibreFMIgnoredScrobbleRemoved(t *testing.T) {
	f := newFake()
	f.secrets["librefm_session_key"] = "session"
	f.libreIgnored = true
	f.values[libreFMQueueKey] = json.RawMessage(`[{"artist":"Artist","track":"Song","duration":100,"timestamp":100}]`)
	p := newPlugin(f.call)
	p.cfg = map[string]string{"librefm_enabled": "true"}
	if err := p.flushLibreFM(); err == nil || !strings.Contains(err.Error(), "ignored scrobble") {
		t.Fatalf("ignored result: %v", err)
	}
	if string(f.values[libreFMQueueKey]) != "[]" {
		t.Fatal("ignored listen remained queued")
	}
}

func TestLibreFMDefaultsDisabled(t *testing.T) {
	f := newFake()
	p := newPlugin(f.call)
	f.secrets["librefm_session_key"] = "existing"
	if p.libreFMEnabled() {
		t.Fatal("Libre.fm must default to disabled")
	}
}
