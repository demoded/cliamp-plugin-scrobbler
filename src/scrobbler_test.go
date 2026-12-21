package scrobbler

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
)

type fakeHost struct {
	now                  int64
	values               map[string]json.RawMessage
	secrets              map[string]string
	requests             []url.Values
	listenBrainzRequests []map[string]any
	listenBrainzFail     bool
	listenBrainzStatus   int
	libreRequests        []url.Values
	libreFail            bool
	libreIgnored         bool
	fail                 bool
	ignored              bool
	files                map[string]string
	messages             []string
	storeFail            bool
	configValues         map[string]string
}

func newFake() *fakeHost {
	return &fakeHost{values: map[string]json.RawMessage{}, secrets: map[string]string{"lastfm_api_secret": "secret", "session_key": "session", "username": "alice"}}
}
func copyResult(out any, v any) error {
	if out == nil {
		return nil
	}
	b, e := json.Marshal(v)
	if e != nil {
		return e
	}
	return json.Unmarshal(b, out)
}
func (f *fakeHost) call(method string, params, out any) error {
	m := map[string]any{}
	b, _ := json.Marshal(params)
	_ = json.Unmarshal(b, &m)
	switch method {
	case "time":
		return copyResult(out, f.now)
	case "ui.message":
		f.messages = append(f.messages, fmt.Sprint(m["text"]))
	case "config":
		if f.configValues != nil {
			return copyResult(out, f.configValues)
		}
		return copyResult(out, map[string]string{"lastfm_api_key": "key"})
	case "credentials.get":
		return copyResult(out, f.secrets[fmt.Sprint(m["key"])])
	case "credentials.set":
		f.secrets[fmt.Sprint(m["key"])] = fmt.Sprint(m["value"])
	case "credentials.delete":
		delete(f.secrets, fmt.Sprint(m["key"]))
	case "store.get":
		if v, ok := f.values[fmt.Sprint(m["key"])]; ok {
			return json.Unmarshal(v, out)
		}
		return nil
	case "store.set":
		if f.storeFail {
			return errors.New("store full")
		}
		v, _ := json.Marshal(m["value"])
		f.values[fmt.Sprint(m["key"])] = v
	case "store.delete":
		if f.storeFail {
			return errors.New("store unavailable")
		}
		delete(f.values, fmt.Sprint(m["key"]))
	case "fs.read":
		content, ok := f.files[fmt.Sprint(m["path"])]
		if !ok {
			return errors.New("file not found")
		}
		return copyResult(out, content)
	case "http.post", "http.get":
		if fmt.Sprint(m["url"]) == "https://api.listenbrainz.org/1/submit-listens" {
			f.listenBrainzRequests = append(f.listenBrainzRequests, m)
			if f.listenBrainzFail {
				return errors.New("offline")
			}
			status := f.listenBrainzStatus
			if status == 0 {
				status = 200
			}
			return copyResult(out, map[string]any{"status": status, "body": `{"status":"ok"}`})
		}
		if strings.HasPrefix(fmt.Sprint(m["url"]), libreFMEndpoint) {
			form, err := url.ParseQuery(fmt.Sprint(m["body"]))
			if err != nil {
				return err
			}
			f.libreRequests = append(f.libreRequests, form)
			if f.libreFail {
				return errors.New("offline")
			}
			body := `{"scrobbles":{"@attr":{"accepted":1,"ignored":0}}}`
			switch form.Get("method") {
			case "auth.getToken":
				body = `{"token":"libre-token"}`
			case "auth.getSession":
				body = `{"session":{"key":"libre-session","name":"libre-user"}}`
			case "track.updateNowPlaying":
				body = `{"ok":true}`
			case "track.scrobble":
				if f.libreIgnored {
					body = `{"scrobbles":{"@attr":{"accepted":0,"ignored":1},"scrobble":{"ignoredMessage":{"code":"1","#text":"ignored"}}}}`
				}
			}
			return copyResult(out, map[string]any{"status": 200, "body": body})
		}
		query := fmt.Sprint(m["body"])
		if method == "http.get" {
			u, err := url.Parse(fmt.Sprint(m["url"]))
			if err != nil {
				return err
			}
			query = u.RawQuery
		}
		form, e := url.ParseQuery(query)
		if e != nil {
			return e
		}
		f.requests = append(f.requests, form)
		if f.fail {
			return errors.New("offline")
		}
		body := `{"scrobbles":{"@attr":{"accepted":1,"ignored":0}}}`
		switch form.Get("method") {
		case "auth.getToken":
			body = `{"token":"testtoken"}`
		case "auth.getSession":
			body = `{"session":{"key":"newkey","name":"newuser"}}`
		case "track.getInfo":
			body = `{"track":{"userloved":"0"}}`
		case "track.love", "track.updateNowPlaying":
			body = `{"ok":true}`
		}
		if f.ignored && form.Get("method") == "track.scrobble" {
			body = `{"scrobbles":{"@attr":{"accepted":0,"ignored":1},"scrobble":{"ignoredMessage":{"code":"1","#text":"ignored"}}}}`
		}
		return copyResult(out, map[string]any{"status": 200, "body": body})
	}
	return nil
}

func TestRulesImportPersistenceAndFailures(t *testing.T) {
	f := newFake()
	p := newPlugin(f.call)
	contents := "[[rule]]\nname='Custom'\ntype='replace'\nfield='title'\npattern=' vinyl$'\nreplacement=''\n"
	args, _ := json.Marshal([]string{contents})
	if _, err := p.handle("command.rules-set", args); err != nil {
		t.Fatal(err)
	}
	if got, _ := applyRules(track{Artist: "Artist", Title: "Song vinyl"}, p.rules, false); got.Title != "Song" {
		t.Fatal(got)
	}
	p2 := newPlugin(f.call)
	p2.loadRules()
	if got, _ := applyRules(track{Artist: "Artist", Title: "Song vinyl"}, p2.rules, false); got.Title != "Song" {
		t.Fatal("rules not restored", got)
	}
	bad, _ := json.Marshal([]string{"[[rule]]\npattern='('\n"})
	if _, err := p.handle("command.rules-set", bad); err == nil {
		t.Fatal("invalid rules accepted")
	}
	f.storeFail = true
	other, _ := json.Marshal([]string{"[[rule]]\ntype='replace'\nfield='title'\npattern='Song'\nreplacement='Changed'\n"})
	if _, err := p.handle("command.rules-set", other); err == nil {
		t.Fatal("store failure accepted")
	}
	if got, _ := applyRules(track{Artist: "Artist", Title: "Song vinyl"}, p.rules, false); got.Title != "Song" {
		t.Fatal("failure changed active rules", got)
	}
	f.storeFail = false
	if got, err := p.handle("command.rules-get", nil); err != nil || got != contents {
		t.Fatalf("get=%v err=%v", got, err)
	}
	f.values["queue"] = json.RawMessage(`[1]`)
	if _, err := p.handle("command.rules-clear", nil); err != nil {
		t.Fatal(err)
	}
	if _, exists := f.values[rulesStoreKey]; exists {
		t.Fatal("rules were not removed")
	}
	if string(f.values["queue"]) != "[1]" {
		t.Fatal("queue changed")
	}
}

func TestCustomRulesApplyInOrderAndPreview(t *testing.T) {
	f := newFake()
	f.files = map[string]string{"rules.toml": `
[[rule]]
name = "Extract"
type = "extract"
source = "title"
pattern = '^(.+) - (.+)$'
artist = '$1'
title = '$2'
[[rule]]
name = "Remove label"
type = "replace"
field = "title"
pattern = ' \(clip\)$'
replacement = ''
[[rule]]
name = "Disabled"
enabled = false
type = "replace"
field = "title"
pattern = '.'
replacement = ''
`}
	p := newPlugin(f.call)
	f.values[rulesStoreKey], _ = json.Marshal(f.files["rules.toml"])
	p.loadRules()
	if p.rulesError != "" {
		t.Fatal(p.rulesError)
	}
	result, err := p.previewRules(json.RawMessage(`["Channel", "Artist - Song (clip)"]`))
	if err != nil {
		t.Fatal(err)
	}
	text := result.(string)
	if !strings.Contains(text, `Result: artist="Artist" title="Song"`) || !strings.Contains(text, "Disabled: disabled") {
		t.Fatal(text)
	}
	if len(f.requests) != 0 {
		t.Fatal("preview contacted Last.fm")
	}
}

func TestInvalidRulesFallbackToDefaults(t *testing.T) {
	f := newFake()
	f.files = map[string]string{"bad.toml": "[[rule]]\nname='Bad pattern'\ntype='replace'\nfield='title'\npattern='('\nreplacement=''\n"}
	p := newPlugin(f.call)
	f.values[rulesStoreKey], _ = json.Marshal(f.files["bad.toml"])
	p.loadRules()
	if !strings.Contains(p.rulesError, "Bad pattern") {
		t.Fatalf("missing error: %q", p.rulesError)
	}
	got, _ := applyRules(track{Artist: "Channel", Title: "Artist - Song (Official Video)"}, p.rules, false)
	if got.Artist != "Artist" || got.Title != "Song" {
		t.Fatalf("default fallback: %+v", got)
	}
	if _, err := compileRules("[[rule]]\nname='x'\ntype='replace'\nfield='title'\npattern='x'\nreplacement=''\ntypo=true\n"); err == nil {
		t.Fatal("unknown key accepted")
	}
}

func TestRulesDoNotEraseArtistOrTitle(t *testing.T) {
	rules, err := compileRules("[[rule]]\ntype='replace'\nfield='title'\npattern='.*'\nreplacement=''\n")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := applyRules(track{Artist: "Artist", Title: "Song"}, rules, false)
	if got.Title != "Song" {
		t.Fatalf("title erased: %+v", got)
	}
}

func TestSampleVinylRule(t *testing.T) {
	content, err := os.ReadFile("../scrobbler-rules.toml")
	if err != nil {
		t.Fatal(err)
	}
	rules, err := compileRules(string(content))
	if err != nil {
		t.Fatal(err)
	}
	if len(rules) != 1 {
		t.Fatalf("expected one example rule, got %d", len(rules))
	}
	for _, tc := range []struct{ input, want string }{
		{"Song Vinyl", "Song"},
		{"Song vinyl", "Song"},
		{"Vinyl Dreams", "Vinyl Dreams"},
		{"Song on vinyl record", "Song on vinyl record"},
	} {
		got, _ := applyRules(track{Artist: "Artist", Title: tc.input}, rules, false)
		if got.Title != tc.want {
			t.Errorf("title %q: got %q, want %q", tc.input, got.Title, tc.want)
		}
	}
}

func TestCustomRulesFollowEmbeddedDefaults(t *testing.T) {
	content, err := os.ReadFile("../scrobbler-rules.toml")
	if err != nil {
		t.Fatal(err)
	}
	f := newFake()
	f.files = map[string]string{"rules.toml": string(content)}
	p := newPlugin(f.call)
	f.values[rulesStoreKey], _ = json.Marshal(f.files["rules.toml"])
	p.loadRules()
	if p.rulesError != "" {
		t.Fatal(p.rulesError)
	}
	result, err := p.previewRules(json.RawMessage(`["Channel", "Artist - Song vinyl (Official Video)"]`))
	if err != nil {
		t.Fatal(err)
	}
	text := result.(string)
	if !strings.Contains(text, `Result: artist="Artist" title="Song"`) {
		t.Fatal(text)
	}
	if strings.Index(text, "Remove bracketed text:") >= strings.Index(text, "Remove vinyl suffix:") {
		t.Fatal("custom rule ran before defaults: ", text)
	}
	p.loadRules()
	if len(p.rules) != len(defaultRules())+1 {
		t.Fatalf("rules duplicated on reload: %d", len(p.rules))
	}
}

func TestProviderProfilesMatchOriginalTrackPath(t *testing.T) {
	f := newFake()
	f.files = map[string]string{"rules.toml": `
[[rule]]
name = "Global suffix"
type = "replace"
field = "title"
pattern = ' vinyl$'
replacement = ''

[[profile]]
name = "Spotify"
path_pattern = '^spotify:'
use_defaults = false

[[profile.rule]]
name = "Spotify suffix"
type = "replace"
field = "title"
pattern = ' \(Deluxe\)$'
replacement = ''

[[profile]]
name = "YouTube"
path_pattern = '^https://(www\.)?youtube\.com/'
use_defaults = true

[[profile.rule]]
name = "YouTube suffix"
type = "replace"
field = "title"
pattern = ' HD$'
replacement = ''
`}
	p := newPlugin(f.call)
	f.values[rulesStoreKey], _ = json.Marshal(f.files["rules.toml"])
	p.loadRules()
	if p.rulesError != "" {
		t.Fatal(p.rulesError)
	}
	cases := []struct{ path, input, artist, title, profile string }{
		{"spotify:track:123", "Track (Live) vinyl", "Original", "Track (Live)", "Spotify"},
		{"spotify:track:123", "Track (Deluxe)", "Original", "Track", "Spotify"},
		{"https://www.youtube.com/watch?v=123", "Artist - Track HD (Official Video)", "Artist", "Track", "YouTube"},
		{"https://example.com/track", "Artist - Track (Live)", "Artist", "Track", "default"},
		{"", "Artist - Track (Live)", "Artist", "Track", "default"},
	}
	for _, tc := range cases {
		rules, profile := p.rulesFor(tc.path)
		got, _ := applyRules(track{Artist: "Original", Title: tc.input, Path: tc.path}, rules, false)
		if profile != tc.profile || got.Artist != tc.artist || got.Title != tc.title {
			t.Errorf("%s: got profile=%q track=%+v", tc.path, profile, got)
		}
	}
	result, err := p.previewRules(json.RawMessage(`["Original", "Track (Live)", "", "spotify:track:123"]`))
	if err != nil || !strings.Contains(result.(string), "Profile: Spotify") || !strings.Contains(result.(string), `title="Track (Live)"`) {
		t.Fatalf("preview=%v err=%v", result, err)
	}
	_, err = p.handle("track.change", json.RawMessage(`{"artist":"Original","title":"Track (Live)","path":"spotify:track:123","duration":90}`))
	if err != nil || p.current.track.Title != "Track (Live)" {
		t.Fatalf("real event=%+v err=%v", p.current, err)
	}
}

func TestInvalidProfileFallsBackAndDoesNotExposePath(t *testing.T) {
	f := newFake()
	f.files = map[string]string{"bad.toml": "[[profile]]\nname='Bad'\npath_pattern='('\n"}
	p := newPlugin(f.call)
	f.values[rulesStoreKey], _ = json.Marshal(f.files["bad.toml"])
	p.loadRules()
	if !strings.Contains(p.rulesError, "profile Bad") {
		t.Fatalf("missing error: %q", p.rulesError)
	}
	result, err := p.previewRules(json.RawMessage(`["Artist", "Song", "", "https://example.com/?token=secret"]`))
	if err != nil || strings.Contains(result.(string), "token=secret") {
		t.Fatalf("preview=%v err=%v", result, err)
	}
}

func TestBuiltInYouTubeProfile(t *testing.T) {
	p := newPlugin(newFake().call)
	cases := []struct{ path, title, artist, wantTitle, wantArtist string }{
		{"https://www.youtube.com/watch?v=1", "Artist - Song (Official Video) | Label", "Channel - Topic", "Song", "Artist"},
		{"https://youtu.be/abc", "A1. Artist - Song [HD]", "Channel", "Song", "Artist"},
		{"https://music.youtube.com/watch?v=1", "Song (Remix)", "Artist - Topic", "Song (Remix)", "Artist"},
		{"ytsearch:example", "Song (Official Visualization) extra", "Artist", "Song extra", "Artist"},
		{"https://youtube.com/watch?v=1", "AC-DC - Song (Official Video)", "Channel", "Song", "AC-DC"},
		{"https://youtube.com/watch?v=1", `Dalton - "Rock Will Never Die" - Official Music Video`, "Channel", "Rock Will Never Die", "Dalton"},
		{"https://www.youtube.com/watch?v=fggLIeaFc0c", `Iron Mask - "Here And Now" - Official Lyric Video`, "Frontiers Music srl", "Here And Now", "Iron Mask"},
		{"https://youtube.com/watch?v=1", `Artist - Song - Lyrics Video`, "Channel", "Song", "Artist"},
		{"https://youtube.com/watch?v=1", `Artist - Song - Official Lyric Video Interview`, "Channel", "Song - Official Lyric Video Interview", "Artist"},
		{"https://youtube.com/watch?v=1", `Artist - "Song"`, "Channel", "Song", "Artist"},
		{"https://youtube.com/watch?v=1", `Artist Name - "track name"`, "Channel", "track name", "Artist Name"},
		{"https://youtube.com/watch?v=1", `Annie Lennox - No More "I Love You's" (Live from Top of the Pops: Christmas Special, 1995)`, "Channel", `No More "I Love You's"`, "Annie Lennox"},
		{"https://youtube.com/watch?v=1", `"Artist - Song"`, "Channel", "Song", "Artist"},
		{"https://www.youtube.com/watch?v=0hxJQliUTDw", "ピンク・レディー「渚のシンドバッド」", "Victor Entertainment", "渚のシンドバッド", "ピンク・レディー"},
		{"https://youtube.com/watch?v=1", "ピンク・レディー 「渚のシンドバッド」 (Official Video)", "Channel", "渚のシンドバッド", "ピンク・レディー"},
		{"https://youtube.com/watch?v=1", "X-JAPAN「紅」", "Channel", "紅", "X-JAPAN"},
		{"https://youtube.com/watch?v=1", "Artist - Song「Live」", "Channel", "Song「Live」", "Artist"},
		{"https://youtube.com/watch?v=1", "「Song」", "Channel", "「Song」", "Channel"},
	}
	for _, tc := range cases {
		rules, profile := p.rulesFor(tc.path)
		got, _ := applyRules(track{Title: tc.title, Artist: tc.artist}, rules, false)
		if profile != "YouTube (built-in)" || got.Title != tc.wantTitle || got.Artist != tc.wantArtist {
			t.Errorf("%q: profile=%s got=%+v", tc.title, profile, got)
		}
	}
	_, profile := p.rulesFor("https://youtube.com.evil.example/watch?v=1")
	if profile != "default" {
		t.Fatalf("unexpected profile: %s", profile)
	}
}

func TestYouTubeEquipmentSuffixBeforeArtistSplit(t *testing.T) {
	content, err := os.ReadFile("../scrobbler-rules.toml")
	if err != nil {
		t.Fatal(err)
	}
	f := newFake()
	f.files = map[string]string{"rules.toml": string(content)}
	p := newPlugin(f.call)
	f.values[rulesStoreKey], _ = json.Marshal(f.files["rules.toml"])
	p.loadRules()
	if p.rulesError != "" {
		t.Fatal(p.rulesError)
	}
	for _, tc := range []struct{ path, title, artist, wantTitle, wantArtist string }{
		{"https://youtube.com/watch?v=1", "Song - Technics 1200G / Hana MH", "Artist", "Song", "Artist"},
		{"https://youtu.be/a", "Artist - Song - Technics 1200G / Hana MH", "Channel", "Song", "Artist"},
		{"https://youtube.com/watch?v=1", "Artist - Song (Remix) - Technics 1200G / Hana MH", "Channel", "Song (Remix)", "Artist"},
		{"https://youtube.com/watch?v=1", "Phil Collins - Against All Odds (2018 Vinyl LP) - Technics 1200G / Hana MH", "Channel", "Against All Odds", "Phil Collins"},
		{"https://youtube.com/watch?v=1", "Artist - Song [Vinyl LP] (Remix)", "Channel", "Song (Remix)", "Artist"},
		{"https://youtube.com/watch?v=1", "Artist - Song (1998 remaster)", "Channel", "Song", "Artist"},
		{"https://youtube.com/watch?v=1", "Artist - Song - Technics 1200G / Hana MH review", "Channel", "Song - Technics 1200G / Hana MH review", "Artist"},
	} {
		rules, _ := p.rulesFor(tc.path)
		got, _ := applyRules(track{Title: tc.title, Artist: tc.artist}, rules, false)
		if got.Title != tc.wantTitle || got.Artist != tc.wantArtist {
			t.Errorf("%q: got %+v", tc.title, got)
		}
	}
}
func TestSignature(t *testing.T) {
	params := map[string]string{"method": "track.scrobble", "api_key": "key", "artist": "Björk", "format": "json", "track": "A & B"}
	sum := md5.Sum([]byte("api_keykeyartistBjörkmethodtrack.scrobbletrackA & Bsecret"))
	if got, want := signature(params, "secret"), hex.EncodeToString(sum[:]); got != want {
		t.Fatalf("signature %s, want %s", got, want)
	}
}
func TestScrobbleCountsListeningNotSeekOrPause(t *testing.T) {
	f := newFake()
	f.now = 100000
	p := newPlugin(f.call)
	p.cfg = map[string]string{"lastfm_api_key": "key"}
	p.current = &session{track: track{Artist: "Artist", Title: "Song", Duration: 100}, started: f.now}
	step := func(time int64, pos float64, status string) {
		f.now = time
		if err := p.onState(track{Position: pos, Status: status}); err != nil {
			t.Fatal(err)
		}
	}
	step(100000, 0, "playing")
	step(110000, 10, "playing")
	step(111000, 80, "playing")
	step(112000, 80, "paused")
	step(212000, 80, "playing")
	step(251000, 119, "playing")
	if len(f.requests) != 1 || f.requests[0].Get("method") != "track.scrobble" {
		t.Fatalf("requests: %v; listened %v", f.requests, p.current.listened)
	}
	if got := f.requests[0].Get("timestamp"); got != "100" {
		t.Fatalf("timestamp %s", got)
	}
	if err := p.onState(track{Status: "playing", Position: 120}); err != nil {
		t.Fatal(err)
	}
	if len(f.requests) != 1 {
		t.Fatal("duplicate scrobble")
	}
}
func TestRetryPersistsAndRemovesOnlyAfterSuccess(t *testing.T) {
	f := newFake()
	f.fail = true
	p := newPlugin(f.call)
	p.cfg = map[string]string{"lastfm_api_key": "key"}
	p.current = &session{track: track{Artist: "Artist", Title: "Song", Duration: 90}, started: 100000}
	if err := p.record(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(f.values["queue"]), "Artist") {
		t.Fatal("failed scrobble was not persisted")
	}
	f.fail = false
	if err := p.flush(); err != nil {
		t.Fatal(err)
	}
	if string(f.values["queue"]) != "[]" {
		t.Fatalf("queue after retry: %s", f.values["queue"])
	}
}

func TestRecreatedModuleRestoresConfigBeforeRetry(t *testing.T) {
	f := newFake()
	f.values["queue"] = json.RawMessage(`[{"artist":"Destynation","track":"Threshold of Pain","duration":274,"timestamp":100}]`)
	rules := "[[rule]]\ntype='replace'\nfield='title'\npattern=' vinyl$'\nreplacement=''\n"
	f.values[rulesStoreKey], _ = json.Marshal(rules)
	p := newPlugin(f.call) // cliamp recreates the module without another app.start event.
	if _, err := p.handle("timer", nil); err != nil {
		t.Fatal(err)
	}
	if len(f.requests) != 1 || f.requests[0].Get("method") != "track.scrobble" || f.requests[0].Get("artist") != "Destynation" {
		t.Fatalf("queued listen was not retried: requests=%v queue=%s", f.requests, f.values["queue"])
	}
	if string(f.values["queue"]) != "[]" {
		t.Fatalf("accepted listen remained queued: %s", f.values["queue"])
	}
	if _, err := p.handle("track.change", json.RawMessage(`{"artist":"Artist","title":"Song vinyl","duration":100}`)); err != nil {
		t.Fatal(err)
	}
	if p.current == nil || p.current.track.Title != "Song" {
		t.Fatalf("saved custom rules were not restored: %+v", p.current)
	}
}

func TestScrobbleStatusMessages(t *testing.T) {
	f := newFake()
	f.now = 100000
	p := newPlugin(f.call)
	p.cfg = map[string]string{"lastfm_api_key": "key"}
	_, err := p.handle("track.change", json.RawMessage(`{"title":"Artist - Song (Official Video)","artist":"Channel","duration":90}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(f.messages) != 1 || f.messages[0] != "Scrobbling: Artist - Song" {
		t.Fatalf("tracking messages: %v", f.messages)
	}

	f.fail = true
	if err := p.record(); err != nil {
		t.Fatal(err)
	}
	for _, message := range f.messages {
		if strings.HasPrefix(message, "Scrobbled:") {
			t.Fatalf("reported success while offline: %v", f.messages)
		}
	}
	f.fail = false
	if err := p.flush(); err != nil {
		t.Fatal(err)
	}
	if got := f.messages[len(f.messages)-1]; got != "Scrobbled: Artist - Song" {
		t.Fatalf("retry success message: %q", got)
	}
}

func TestScrobbleStatusNamesAcceptedQueuedTrack(t *testing.T) {
	f := newFake()
	p := newPlugin(f.call)
	p.cfg = map[string]string{"lastfm_api_key": "key"}
	if err := p.enqueue(scrobble{Artist: "Earlier", Track: "Queued", Duration: 90, Timestamp: 100}); err != nil {
		t.Fatal(err)
	}
	p.current = &session{track: track{Artist: "Current", Title: "Playing", Duration: 90}, started: 200000}
	if err := p.record(); err != nil {
		t.Fatal(err)
	}
	if len(f.messages) != 1 || f.messages[0] != "Scrobbled: Earlier - Queued" {
		t.Fatalf("wrong queued-track notification: %v", f.messages)
	}
}
func TestIgnoredScrobbleIsNotReportedAsAccepted(t *testing.T) {
	f := newFake()
	f.ignored = true
	p := newPlugin(f.call)
	p.cfg = map[string]string{"lastfm_api_key": "key"}
	err := p.submit(scrobble{Artist: "A", Track: "T", Duration: 100, Timestamp: 100})
	if err == nil || !strings.Contains(err.Error(), "ignored scrobble") {
		t.Fatalf("got %v", err)
	}
}
func TestAuthorization(t *testing.T) {
	f := newFake()
	p := newPlugin(f.call)
	p.cfg = map[string]string{"lastfm_api_key": "key"}
	if _, err := p.handle("command.lastfm-auth-start", nil); err != nil {
		t.Fatal(err)
	}
	if f.secrets["auth_token"] != "testtoken" {
		t.Fatal("token not saved")
	}
	if _, err := p.handle("command.lastfm-auth-finish", nil); err != nil {
		t.Fatal(err)
	}
	if f.secrets["session_key"] != "newkey" || f.secrets["username"] != "newuser" || f.secrets["auth_token"] != "" {
		t.Fatalf("bad credentials: %v", f.secrets)
	}
}

func TestSanitizeTrack(t *testing.T) {
	tests := []struct{ title, artist, wantTitle, wantArtist string }{
		{"Song (Official Video)", "Artist - Topic", "Song", "Artist"},
		{"Song (Official Visualization)", "Artist - TOPIC", "Song", "Artist"},
		{"Song [official music video] (Official Audio)", "Björk - Topic", "Song", "Björk"},
		{"Song (Lyric Video)", "Artist", "Song", "Artist"},
		{"Song (Live) (Official Video)", "Artist - Topic", "Song", "Artist"},
		{"Song (Official Video Game)", "A Topic", "Song", "A Topic"},
		{"Song (Official Video) Remix", "Artist - Topic Band", "Song Remix", "Artist - Topic Band"},
		{"(Official Visualization) Song", "Artist", "Song", "Artist"},
		{"Song [Official Audio] (Official Video) Remix", "Artist", "Song Remix", "Artist"},
		{"Artist - Song (Official Video)", "Channel - Topic", "Song", "Artist"},
		{"Artist-Song", "Channel", "Song", "Artist"},
		{"Artist – Song - Remix", "Channel", "Song - Remix", "Artist"},
		{"Artist — Song [Official Audio]", "Channel", "Song", "Artist"},
		{"Artist: Song [Live]", "Channel", "Song", "Artist"},
		{"Artist:Song (feat. Guest)", "Channel", "Song", "Artist"},
		{"Song (Live - 2024) [HD] Remix", "Artist", "Song Remix", "Artist"},
		{"Song (Live (2024))", "Artist", "Song", "Artist"},
		{"Song [Live (2024)]", "Artist", "Song", "Artist"},
		{"Artist:", "Channel", "Artist:", "Channel"},
		{"Femme Fatale (Official Video) | Napalm Records", "Artist", "Femme Fatale", "Artist"},
		{"Artist - Song (Official Video) | Channel - Topic", "Channel", "Song", "Artist"},
		{"Song | Label | Extra", "Artist", "Song", "Artist"},
		{"- Song", "Channel", "- Song", "Channel"},
		{"Artist -", "Channel", "Artist -", "Channel"},
	}
	for _, tt := range tests {
		got := sanitizeTrack(track{Title: tt.title, Artist: tt.artist})
		if got.Title != tt.wantTitle || got.Artist != tt.wantArtist {
			t.Errorf("sanitizeTrack(%q, %q) = (%q, %q), want (%q, %q)", tt.title, tt.artist, got.Title, got.Artist, tt.wantTitle, tt.wantArtist)
		}
	}
}

func TestCleanMetadataUsedForLastFM(t *testing.T) {
	f := newFake()
	f.now = 100000
	p := newPlugin(f.call)
	p.cfg = map[string]string{"lastfm_api_key": "key"}
	p.nowPlaying = true
	if _, err := p.handle("track.change", json.RawMessage(`{"title":"Artist - Song (Official Video)","artist":"Channel - Topic","album":"Album","duration":100}`)); err != nil {
		t.Fatal(err)
	}
	if err := p.record(); err != nil {
		t.Fatal(err)
	}
	if len(f.requests) != 2 {
		t.Fatalf("expected now playing and scrobble requests, got %d", len(f.requests))
	}
	for _, request := range f.requests {
		if request.Get("artist") != "Artist" || request.Get("track") != "Song" || request.Get("album") != "Album" {
			t.Fatalf("unexpected Last.fm metadata: %v", request)
		}
	}
}
