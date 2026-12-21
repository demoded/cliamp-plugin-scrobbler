package scrobbler

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

type hostCall func(string, any, any) error

// NewHandler connects the scrobbler to the cliamp host services.
func NewHandler(call func(string, any, any) error) func(string, json.RawMessage) (any, error) {
	return newPlugin(call).handle
}

type track struct {
	Title       string  `json:"title"`
	Artist      string  `json:"artist"`
	Album       string  `json:"album"`
	Path        string  `json:"path"`
	Duration    float64 `json:"duration"`
	Position    float64 `json:"position"`
	Status      string  `json:"status"`
	Stream      bool    `json:"stream"`
	StreamTitle *string `json:"stream_title"`
}
type scrobble struct {
	Artist    string `json:"artist"`
	Track     string `json:"track"`
	Album     string `json:"album,omitempty"`
	Duration  int    `json:"duration"`
	Timestamp int64  `json:"timestamp"`
}
type session struct {
	track                 track
	started               int64
	listened              float64
	lastPosition          float64
	lastTime              int64
	lastPlaying           bool
	submitted             bool
	listenBrainzSubmitted bool
	libreFMSubmitted      bool
	nowSent               bool
	trackingNotified      bool
	radio                 bool
	radioTitle            string
}
type pluginState struct {
	call         hostCall
	cfg          map[string]string
	current      *session
	enabled      bool
	threshold    float64
	nowPlaying   bool
	radioEnabled bool
	radioStation *track
	rules        []rule
	customRules  []rule
	profiles     []ruleProfile
	rulesError   string
}

func newPlugin(c hostCall) *pluginState {
	return &pluginState{call: c, enabled: true, radioEnabled: true, threshold: 0.5, rules: defaultRules()}
}
func (p *pluginState) log(level, msg string) {
	_ = p.call("log", map[string]string{"level": level, "message": msg}, nil)
}
func (p *pluginState) message(msg string) {
	_ = p.call("ui.message", map[string]string{"text": "Scrobbler: " + msg}, nil)
}
func (p *pluginState) playbackMessage(status, artist, title string) {
	_ = p.call("ui.message", map[string]string{"text": status + ": " + artist + " - " + title}, nil)
}
func (p *pluginState) notifyTracking() {
	if p.current == nil || p.current.trackingNotified || !p.enabled || !validSession(p.current) {
		return
	}
	p.current.trackingNotified = true
	p.playbackMessage("Scrobbling", p.current.track.Artist, p.current.track.Title)
}
func (p *pluginState) now() int64 {
	var n int64
	if p.call("time", nil, &n) != nil {
		return 0
	}
	return n
}
func (p *pluginState) secret(key string) string {
	var s string
	_ = p.call("credentials.get", map[string]string{"key": key}, &s)
	return strings.TrimSpace(s)
}
func (p *pluginState) lastFMConfigured() bool {
	return strings.TrimSpace(p.cfg["lastfm_api_key"]) != "" || p.secret("session_key") != ""
}
func (p *pluginState) listenBrainzEnabled() bool {
	return !strings.EqualFold(strings.TrimSpace(p.cfg["listenbrainz_enabled"]), "false") && p.secret("listenbrainz_token") != ""
}
func (p *pluginState) config() error {
	if err := p.call("config", nil, &p.cfg); err != nil {
		return err
	}
	p.enabled = !strings.EqualFold(strings.TrimSpace(p.cfg["scrobbling_enabled"]), "false")
	p.nowPlaying = strings.EqualFold(strings.TrimSpace(p.cfg["now_playing"]), "true")
	p.radioEnabled = !strings.EqualFold(strings.TrimSpace(p.cfg["radio_enabled"]), "false")
	p.threshold = 0.5
	if v, err := strconv.ParseFloat(strings.TrimSpace(p.cfg["threshold"]), 64); err == nil && v > 0 && v <= 1 {
		p.threshold = v
	}
	return nil
}
func (p *pluginState) initialize() error {
	if err := p.config(); err != nil {
		return err
	}
	if p.cfg == nil {
		p.cfg = map[string]string{}
	}
	p.loadRules()
	_ = p.call("timer.every", map[string]any{"id": "retry", "seconds": 60}, nil)
	return nil
}
func (p *pluginState) credentials() (string, string, string, error) {
	key := strings.TrimSpace(p.cfg["lastfm_api_key"])
	secret := p.secret("lastfm_api_secret")
	session := p.secret("session_key")
	if key == "" || secret == "" {
		return "", "", "", errors.New("configure your Last.fm API key and shared secret in cliamp setup scrobbler")
	}
	return key, secret, session, nil
}
func signature(params map[string]string, secret string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		if k != "format" && k != "api_sig" && k != "callback" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var s strings.Builder
	for _, k := range keys {
		s.WriteString(k)
		s.WriteString(params[k])
	}
	s.WriteString(secret)
	hash := md5.Sum([]byte(s.String()))
	return hex.EncodeToString(hash[:])
}

type apiError struct {
	Code    int
	Message string
	Retry   bool
	Ignored bool
}

func (e *apiError) Error() string { return e.Message }
func (p *pluginState) request(method string, args map[string]string, signed, sessionRequired bool) (map[string]json.RawMessage, error) {
	key, secret, sk, err := p.credentials()
	if err != nil {
		return nil, err
	}
	if sessionRequired && sk == "" {
		return nil, errors.New("authorize Last.fm with lastfm-auth-start and lastfm-auth-finish")
	}
	return p.serviceRequest("Last.fm", "https://ws.audioscrobbler.com/2.0/", key, secret, sk, method, args, signed, sessionRequired)
}
func (p *pluginState) serviceRequest(name, endpoint, key, secret, sk, method string, args map[string]string, signed, sessionRequired bool) (map[string]json.RawMessage, error) {
	params := map[string]string{"method": method, "api_key": key}
	for k, v := range args {
		if v != "" {
			params[k] = v
		}
	}
	if sessionRequired {
		params["sk"] = sk
	}
	if signed {
		params["api_sig"] = signature(params, secret)
	}
	params["format"] = "json"
	form := url.Values{}
	for k, v := range params {
		form.Set(k, v)
	}
	var resp struct {
		Status int    `json:"status"`
		Body   string `json:"body"`
	}
	var err error
	if signed {
		err = p.call("http.post", map[string]any{"url": endpoint, "headers": map[string]string{"Content-Type": "application/x-www-form-urlencoded"}, "body": form.Encode()}, &resp)
	} else {
		err = p.call("http.get", map[string]any{"url": endpoint + "?" + form.Encode()}, &resp)
	}
	if err != nil {
		return nil, &apiError{Message: name + " request failed", Retry: true}
	}
	var data map[string]json.RawMessage
	if err = json.Unmarshal([]byte(resp.Body), &data); err != nil {
		return nil, &apiError{Message: fmt.Sprintf("%s returned invalid JSON (HTTP %d)", name, resp.Status), Retry: true}
	}
	if raw, ok := data["error"]; ok {
		var code int
		var message string
		_ = json.Unmarshal(raw, &code)
		_ = json.Unmarshal(data["message"], &message)
		return nil, &apiError{Code: code, Message: fmt.Sprintf("%s error %d: %s", name, code, message), Retry: code == 11 || code == 16 || code == 29}
	}
	if resp.Status < 200 || resp.Status >= 300 {
		return nil, &apiError{Message: fmt.Sprintf("%s HTTP %d", name, resp.Status), Retry: resp.Status == 429 || resp.Status >= 500}
	}
	return data, nil
}
func (p *pluginState) authStart() (any, error) {
	data, err := p.request("auth.getToken", nil, true, false)
	if err != nil {
		return nil, err
	}
	var token string
	if json.Unmarshal(data["token"], &token) != nil || token == "" {
		return nil, errors.New("Last.fm did not return an authorization token")
	}
	if err = p.call("credentials.set", map[string]any{"key": "auth_token", "value": token}, nil); err != nil {
		return nil, err
	}
	u := "https://www.last.fm/api/auth/?" + url.Values{"api_key": {p.cfg["lastfm_api_key"]}, "token": {token}}.Encode()
	_ = p.call("browser.open", map[string]string{"url": u}, nil)
	return "Authorize Scrobbler at " + u + " then run cliamp plugins call scrobbler lastfm-auth-finish", nil
}
func (p *pluginState) authFinish() (any, error) {
	token := p.secret("auth_token")
	if token == "" {
		return nil, errors.New("run lastfm-auth-start first")
	}
	data, err := p.request("auth.getSession", map[string]string{"token": token}, true, false)
	if err != nil {
		return nil, err
	}
	var session struct {
		Key  string `json:"key"`
		Name string `json:"name"`
	}
	if json.Unmarshal(data["session"], &session) != nil || session.Key == "" {
		return nil, errors.New("Last.fm did not return a session key")
	}
	if err = p.call("credentials.set", map[string]any{"key": "session_key", "value": session.Key}, nil); err != nil {
		return nil, err
	}
	if err = p.call("credentials.set", map[string]any{"key": "username", "value": session.Name}, nil); err != nil {
		return nil, err
	}
	_ = p.call("credentials.delete", map[string]string{"key": "auth_token"}, nil)
	return "Connected to Last.fm as " + session.Name, nil
}
func valid(t track) bool {
	return strings.TrimSpace(t.Artist) != "" && strings.TrimSpace(t.Title) != "" && t.Duration > 30
}
func validSession(s *session) bool {
	return s != nil && ((s.radio && strings.TrimSpace(s.track.Artist) != "" && strings.TrimSpace(s.track.Title) != "") || valid(s.track))
}
func (s *session) item() scrobble {
	return scrobble{Artist: strings.TrimSpace(s.track.Artist), Track: strings.TrimSpace(s.track.Title), Album: strings.TrimSpace(s.track.Album), Duration: int(s.track.Duration), Timestamp: s.started / 1000}
}
func paramsFor(s scrobble) map[string]string {
	params := map[string]string{"artist": s.Artist, "track": s.Track, "album": s.Album}
	if s.Duration > 0 {
		params["duration"] = strconv.Itoa(s.Duration)
	}
	return params
}
func (p *pluginState) enqueue(item scrobble) error {
	var queue []scrobble
	if err := p.call("store.get", map[string]string{"key": "queue"}, &queue); err != nil {
		return err
	}
	if len(queue) >= 1000 {
		return errors.New("scrobble queue is full")
	}
	queue = append(queue, item)
	return p.call("store.set", map[string]any{"key": "queue", "value": queue}, nil)
}
func (p *pluginState) submit(item scrobble) error {
	args := paramsFor(item)
	args["timestamp"] = strconv.FormatInt(item.Timestamp, 10)
	data, err := p.request("track.scrobble", args, true, true)
	if err != nil {
		return err
	}
	return checkScrobbleResponse("Last.fm", data)
}
func checkScrobbleResponse(name string, data map[string]json.RawMessage) error {
	var result struct {
		Attr struct {
			Accepted json.Number `json:"accepted"`
			Ignored  json.Number `json:"ignored"`
		} `json:"@attr"`
		Scrobble struct {
			Ignored struct {
				Code json.Number `json:"code"`
				Text string      `json:"#text"`
			} `json:"ignoredMessage"`
		} `json:"scrobble"`
	}
	if err := json.Unmarshal(data["scrobbles"], &result); err != nil {
		return &apiError{Message: "invalid scrobble response", Retry: true}
	}
	if result.Attr.Accepted != "1" {
		if result.Attr.Ignored == "1" {
			return &apiError{Message: name + " ignored scrobble: " + result.Scrobble.Ignored.Text, Ignored: true}
		}
		return &apiError{Message: name + " returned no scrobble acknowledgement", Retry: true}
	}
	return nil
}
func (p *pluginState) flush() error {
	var queue []scrobble
	if err := p.call("store.get", map[string]string{"key": "queue"}, &queue); err != nil {
		return err
	}
	if len(queue) == 0 {
		return nil
	}
	err := p.submit(queue[0])
	if err != nil {
		var api *apiError
		if !errors.As(err, &api) || !api.Ignored {
			return err
		}
		if saveErr := p.call("store.set", map[string]any{"key": "queue", "value": queue[1:]}, nil); saveErr != nil {
			return saveErr
		}
		return err
	}
	if err := p.call("store.set", map[string]any{"key": "queue", "value": queue[1:]}, nil); err != nil {
		return err
	}
	p.playbackMessage("Scrobbled", queue[0].Artist, queue[0].Track)
	return nil
}
func (p *pluginState) record() error {
	if p.current == nil || p.current.submitted || !validSession(p.current) {
		return nil
	}
	if err := p.enqueue(p.current.item()); err != nil {
		return err
	}
	p.current.submitted = true
	if err := p.flush(); err != nil {
		p.log("warn", "Scrobble submission: "+err.Error())
		p.message("scrobble submission failed; see plugin logs")
		return nil
	}
	return nil
}
func (p *pluginState) nowPlayingSend() {
	if p.current == nil || p.current.nowSent || (!p.nowPlaying && !p.current.radio) || !p.enabled || !validSession(p.current) {
		return
	}
	p.current.nowSent = true
	if p.lastFMConfigured() {
		if _, err := p.request("track.updateNowPlaying", paramsFor(p.current.item()), true, true); err != nil {
			p.log("warn", "Last.fm now playing: "+err.Error())
		}
	}
	if p.listenBrainzEnabled() {
		if err := p.submitListenBrainz(p.current.item(), true); err != nil {
			p.log("warn", "ListenBrainz now playing: "+err.Error())
		}
	}
	if p.libreFMEnabled() {
		if _, err := p.libreFMRequest("track.updateNowPlaying", paramsFor(p.current.item()), true); err != nil {
			p.log("warn", "Libre.fm now playing: "+err.Error())
		}
	}
}
func (p *pluginState) onState(t track) error {
	s := p.current
	if s == nil {
		return nil
	}
	if s.radio {
		return p.onRadioState(t)
	}
	now := p.now()
	playing := strings.EqualFold(t.Status, "playing")
	if t.Duration > 0 {
		s.track.Duration = t.Duration
	}
	if s.lastTime > 0 && now >= s.lastTime && s.lastPlaying && playing && p.enabled {
		elapsed := float64(now-s.lastTime) / 1000
		delta := t.Position - s.lastPosition
		if delta > 0 {
			s.listened += math.Min(delta, elapsed+0.25)
		}
	}
	s.lastTime = now
	s.lastPosition = t.Position
	s.lastPlaying = playing
	if playing {
		p.notifyTracking()
		p.nowPlayingSend()
	} else {
		s.nowSent = false
	}
	if p.enabled && valid(s.track) {
		var lastFMErr, listenBrainzErr, libreFMErr error
		if p.lastFMConfigured() && s.listened >= s.track.Duration*p.threshold {
			lastFMErr = p.record()
		}
		if p.listenBrainzEnabled() && s.listened >= math.Min(s.track.Duration*0.5, 240) {
			listenBrainzErr = p.recordListenBrainz()
		}
		if p.libreFMEnabled() && s.listened >= math.Min(s.track.Duration*0.5, 240) {
			libreFMErr = p.recordLibreFM()
		}
		return errors.Join(lastFMErr, listenBrainzErr, libreFMErr)
	}
	return nil
}
func (p *pluginState) love() error {
	if p.current == nil || strings.TrimSpace(p.current.track.Artist) == "" || strings.TrimSpace(p.current.track.Title) == "" {
		return errors.New("current track is missing artist or title")
	}
	user := p.secret("username")
	if user == "" {
		return errors.New("authorize Last.fm first")
	}
	t := p.current.track
	args := map[string]string{"artist": t.Artist, "track": t.Title, "username": user}
	data, err := p.request("track.getInfo", args, false, false)
	if err != nil {
		return err
	}
	var info struct {
		UserLoved json.RawMessage `json:"userloved"`
	}
	if json.Unmarshal(data["track"], &info) != nil || len(info.UserLoved) == 0 {
		return errors.New("Last.fm did not return love state")
	}
	loved := string(info.UserLoved) == "1" || string(info.UserLoved) == `"1"`
	method := "track.love"
	if loved {
		method = "track.unlove"
	}
	if _, err = p.request(method, map[string]string{"artist": t.Artist, "track": t.Title}, true, true); err != nil {
		return err
	}
	if loved {
		p.message("unloved " + t.Artist + " - " + t.Title)
	} else {
		p.message("loved " + t.Artist + " - " + t.Title)
		if valid(t) && !p.current.submitted {
			return p.record()
		}
	}
	return nil
}
func (p *pluginState) handle(method string, raw json.RawMessage) (any, error) {
	// A timed-out Wasm module can be recreated by cliamp without app.start.
	if method == "app.start" || (p.cfg == nil && method != "app.quit") {
		if err := p.initialize(); err != nil {
			return nil, err
		}
	}
	switch method {
	case "app.start":
		return nil, nil
	case "command.ping":
		return "pong", nil
	case "command.rules-test":
		return p.previewRules(raw)
	case "command.rules-set":
		return p.setRules(raw)
	case "command.rules-get":
		return p.getRules()
	case "command.rules-clear":
		return p.clearRules()
	case "command.lastfm-auth-start":
		return p.authStart()
	case "command.lastfm-auth-finish":
		return p.authFinish()
	case "command.librefm-auth-start":
		return p.libreFMAuthStart()
	case "command.librefm-auth-finish":
		return p.libreFMAuthFinish()
	case "command.status":
		var queue []scrobble
		if err := p.call("store.get", map[string]string{"key": "queue"}, &queue); err != nil {
			return nil, err
		}
		var listenBrainzQueue []scrobble
		if err := p.call("store.get", map[string]string{"key": "listenbrainz_queue"}, &listenBrainzQueue); err != nil {
			return nil, err
		}
		var libreQueue []scrobble
		if err := p.call("store.get", map[string]string{"key": libreFMQueueKey}, &libreQueue); err != nil {
			return nil, err
		}
		return map[string]any{"enabled": p.enabled, "connected": p.secret("session_key") != "", "username": p.secret("username"), "queued": len(queue), "listenbrainz_configured": p.secret("listenbrainz_token") != "", "listenbrainz_queued": len(listenBrainzQueue), "librefm_connected": p.secret("librefm_session_key") != "", "librefm_username": p.secret("librefm_username"), "librefm_queued": len(libreQueue)}, nil
	case "command.retry":
		if err := errors.Join(p.flush(), p.flushListenBrainz(), p.flushLibreFM()); err != nil {
			return nil, err
		}
		return "Retry completed", nil
	case "track.change":
		var t track
		if err := json.Unmarshal(raw, &t); err != nil {
			return nil, err
		}
		p.radioStation = nil
		if p.radioEnabled && t.Stream && t.Duration <= 0 {
			station := t
			p.radioStation = &station
		}
		activeRules, _ := p.rulesFor(t.Path)
		clean, _ := applyRules(t, activeRules, false)
		p.current = &session{track: clean, started: p.now()}
		p.notifyTracking()
		p.nowPlayingSend()
		return nil, nil
	case "playback.state":
		var t track
		if err := json.Unmarshal(raw, &t); err != nil {
			return nil, err
		}
		if p.radioStation != nil && t.Duration > 0 && (p.current == nil || !p.current.radio) {
			p.radioStation = nil
		}
		if p.radioStation != nil {
			return nil, p.updateRadio(t)
		}
		return nil, p.onState(t)
	case "playback.stop":
		p.current = nil
		p.radioStation = nil
		return nil, nil
	case "key":
		var k struct {
			Key string `json:"key"`
		}
		if err := json.Unmarshal(raw, &k); err != nil {
			return nil, err
		}
		switch k.Key {
		case "&":
			p.enabled = !p.enabled
			if p.enabled {
				p.message("scrobbling enabled")
			} else {
				p.message("scrobbling disabled")
			}
		case "alt+h":
			if err := p.love(); err != nil {
				p.message("love toggle failed")
				p.log("warn", err.Error())
			}
		}
		return nil, nil
	case "timer":
		if p.enabled {
			if err := p.flush(); err != nil {
				p.log("warn", "Retry: "+err.Error())
			}
			if err := p.flushListenBrainz(); err != nil {
				p.log("warn", "ListenBrainz retry: "+err.Error())
			}
			if err := p.flushLibreFM(); err != nil {
				p.log("warn", "Libre.fm retry: "+err.Error())
			}
		}
		return nil, nil
	case "app.quit":
		return nil, nil
	}
	return nil, nil
}
