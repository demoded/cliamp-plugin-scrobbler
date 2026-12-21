package scrobbler

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const listenBrainzQueueKey = "listenbrainz_queue"

func (p *pluginState) submitListenBrainz(item scrobble, playingNow bool) error {
	token := p.secret("listenbrainz_token")
	if token == "" {
		return errors.New("configure a ListenBrainz user token in cliamp setup scrobbler")
	}
	metadata := map[string]any{
		"artist_name":     item.Artist,
		"track_name":      item.Track,
		"additional_info": map[string]any{"submission_client": "cliamp-scrobbler"},
	}
	if item.Duration > 0 {
		metadata["additional_info"].(map[string]any)["duration"] = item.Duration
	}
	if item.Album != "" {
		metadata["release_name"] = item.Album
	}
	listen := map[string]any{"track_metadata": metadata}
	listenType := "playing_now"
	if !playingNow {
		listenType = "single"
		listen["listened_at"] = item.Timestamp
	}
	body, err := json.Marshal(map[string]any{"listen_type": listenType, "payload": []any{listen}})
	if err != nil {
		return err
	}
	var resp struct {
		Status int `json:"status"`
	}
	if err := p.call("http.post", map[string]any{
		"url":     "https://api.listenbrainz.org/1/submit-listens",
		"headers": map[string]string{"Authorization": "Token " + token, "Content-Type": "application/json"},
		"body":    string(body),
	}, &resp); err != nil {
		return errors.New("ListenBrainz request failed")
	}
	if resp.Status != 200 {
		return fmt.Errorf("ListenBrainz HTTP %d", resp.Status)
	}
	return nil
}

func (p *pluginState) flushListenBrainz() error {
	if strings.EqualFold(strings.TrimSpace(p.cfg["listenbrainz_enabled"]), "false") {
		return nil
	}
	var queue []scrobble
	if err := p.call("store.get", map[string]string{"key": listenBrainzQueueKey}, &queue); err != nil {
		return err
	}
	if len(queue) == 0 {
		return nil
	}
	if err := p.submitListenBrainz(queue[0], false); err != nil {
		return err
	}
	if err := p.call("store.set", map[string]any{"key": listenBrainzQueueKey, "value": queue[1:]}, nil); err != nil {
		return err
	}
	p.playbackMessage("Listened on ListenBrainz", queue[0].Artist, queue[0].Track)
	return nil
}

func (p *pluginState) recordListenBrainz() error {
	if p.current == nil || p.current.listenBrainzSubmitted || !validSession(p.current) {
		return nil
	}
	var queue []scrobble
	if err := p.call("store.get", map[string]string{"key": listenBrainzQueueKey}, &queue); err != nil {
		return err
	}
	if len(queue) >= 1000 {
		return errors.New("ListenBrainz queue is full")
	}
	queue = append(queue, p.current.item())
	if err := p.call("store.set", map[string]any{"key": listenBrainzQueueKey, "value": queue}, nil); err != nil {
		return err
	}
	p.current.listenBrainzSubmitted = true
	if err := p.flushListenBrainz(); err != nil {
		p.log("warn", "ListenBrainz submission: "+err.Error())
		p.message("ListenBrainz submission failed; see plugin logs")
	}
	return nil
}
