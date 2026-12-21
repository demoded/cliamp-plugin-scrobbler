package scrobbler

import (
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
)

// GNU FM accepts a client identifier and signature without app registration.
// These values identify this public client; they are not user credentials.
const libreFMKey = "313eb18f721b4a10d62c25e2bfc9ceab"
const libreFMSecret = "621ed22f3547be9156ca17aabed1438e"
const libreFMEndpoint = "https://libre.fm/2.0/"
const libreFMQueueKey = "librefm_queue"

func (p *pluginState) libreFMEnabled() bool {
	return p.libreFMConfigured() && p.secret("librefm_session_key") != ""
}

func (p *pluginState) libreFMConfigured() bool {
	return strings.EqualFold(strings.TrimSpace(p.cfg["librefm_enabled"]), "true")
}

func (p *pluginState) libreFMRequest(method string, args map[string]string, sessionRequired bool) (map[string]json.RawMessage, error) {
	session := p.secret("librefm_session_key")
	if sessionRequired && session == "" {
		return nil, errors.New("authorize Libre.fm with librefm-auth-start and librefm-auth-finish")
	}
	return p.serviceRequest("Libre.fm", libreFMEndpoint, libreFMKey, libreFMSecret, session, method, args, true, sessionRequired)
}

func (p *pluginState) libreFMAuthStart() (any, error) {
	data, err := p.libreFMRequest("auth.getToken", nil, false)
	if err != nil {
		return nil, err
	}
	var token string
	if json.Unmarshal(data["token"], &token) != nil || token == "" {
		return nil, errors.New("Libre.fm did not return an authorization token")
	}
	if err := p.call("credentials.set", map[string]any{"key": "librefm_auth_token", "value": token}, nil); err != nil {
		return nil, err
	}
	u := "https://libre.fm/api/auth/?" + url.Values{"api_key": {libreFMKey}, "token": {token}}.Encode()
	_ = p.call("browser.open", map[string]string{"url": u}, nil)
	return "Authorize Scrobbler at " + u + " then run cliamp plugins call scrobbler librefm-auth-finish", nil
}

func (p *pluginState) libreFMAuthFinish() (any, error) {
	token := p.secret("librefm_auth_token")
	if token == "" {
		return nil, errors.New("run librefm-auth-start first")
	}
	data, err := p.libreFMRequest("auth.getSession", map[string]string{"token": token}, false)
	if err != nil {
		return nil, err
	}
	var session struct {
		Key  string `json:"key"`
		Name string `json:"name"`
	}
	if json.Unmarshal(data["session"], &session) != nil || session.Key == "" || strings.TrimSpace(session.Name) == "" {
		return nil, errors.New("Libre.fm did not return a session key and username")
	}
	var queue []scrobble
	if err := p.call("store.get", map[string]string{"key": libreFMQueueKey}, &queue); err != nil {
		return nil, err
	}
	if old := p.secret("librefm_username"); len(queue) > 0 && old != "" && !strings.EqualFold(old, session.Name) {
		return nil, errors.New("cannot switch Libre.fm account while listens are queued; retry them first")
	}
	if err := p.call("credentials.set", map[string]any{"key": "librefm_username", "value": session.Name}, nil); err != nil {
		return nil, err
	}
	if err := p.call("credentials.set", map[string]any{"key": "librefm_session_key", "value": session.Key}, nil); err != nil {
		return nil, err
	}
	_ = p.call("credentials.delete", map[string]string{"key": "librefm_auth_token"}, nil)
	return "Connected to Libre.fm as " + session.Name, nil
}

func (p *pluginState) flushLibreFM() error {
	if !p.libreFMConfigured() {
		return nil
	}
	var queue []scrobble
	if err := p.call("store.get", map[string]string{"key": libreFMQueueKey}, &queue); err != nil {
		return err
	}
	if len(queue) == 0 {
		return nil
	}
	args := paramsFor(queue[0])
	args["timestamp"] = strconv.FormatInt(queue[0].Timestamp, 10)
	data, err := p.libreFMRequest("track.scrobble", args, true)
	if err == nil {
		err = checkScrobbleResponse("Libre.fm", data)
	}
	var api *apiError
	if err != nil && (!errors.As(err, &api) || !api.Ignored) {
		return err
	}
	if saveErr := p.call("store.set", map[string]any{"key": libreFMQueueKey, "value": queue[1:]}, nil); saveErr != nil {
		return saveErr
	}
	if err != nil {
		return err
	}
	p.playbackMessage("Scrobbled on Libre.fm", queue[0].Artist, queue[0].Track)
	return nil
}

func (p *pluginState) recordLibreFM() error {
	if p.current == nil || p.current.libreFMSubmitted || !validSession(p.current) {
		return nil
	}
	var queue []scrobble
	if err := p.call("store.get", map[string]string{"key": libreFMQueueKey}, &queue); err != nil {
		return err
	}
	if len(queue) >= 1000 {
		return errors.New("Libre.fm queue is full")
	}
	queue = append(queue, p.current.item())
	if err := p.call("store.set", map[string]any{"key": libreFMQueueKey, "value": queue}, nil); err != nil {
		return err
	}
	p.current.libreFMSubmitted = true
	if err := p.flushLibreFM(); err != nil {
		p.log("warn", "Libre.fm submission: "+err.Error())
		p.message("Libre.fm submission failed; see plugin logs")
	}
	return nil
}
