package scrobbler

import (
	"errors"
	"math"
	"strings"
)

const radioListenThreshold = 120.0

// updateRadio uses ICY metadata as the song boundary, not the station's track event.
func (p *pluginState) updateRadio(t track) error {
	if t.StreamTitle != nil {
		title := strings.TrimSpace(*t.StreamTitle)
		artist, song, ok := strings.Cut(title, " - ")
		if !ok || strings.TrimSpace(artist) == "" || strings.TrimSpace(song) == "" {
			p.current = nil
			return nil
		}
		if p.current == nil || !p.current.radio || p.current.radioTitle != title {
			raw := track{Artist: strings.TrimSpace(artist), Title: title, Path: p.radioStation.Path, Stream: true}
			rules, _ := p.rulesFor(raw.Path)
			clean, _ := applyRules(raw, rules, false)
			p.current = &session{track: clean, started: p.now(), radio: true, radioTitle: title}
		}
	}
	if p.current == nil || !p.current.radio {
		return nil
	}
	return p.onRadioState(t)
}

func (p *pluginState) onRadioState(t track) error {
	s := p.current
	now := p.now()
	playing := strings.EqualFold(t.Status, "playing")
	if s.lastTime > 0 && now >= s.lastTime && s.lastPlaying && playing && p.enabled {
		// A stalled event stream is not proof that playback continued.
		s.listened += math.Min(float64(now-s.lastTime)/1000, 5)
	}
	s.lastTime = now
	s.lastPlaying = playing
	if playing {
		p.notifyTracking()
		p.nowPlayingSend()
	} else {
		s.nowSent = false
	}
	if !p.enabled || !validSession(s) || s.listened < radioListenThreshold {
		return nil
	}
	var lastFMErr, listenBrainzErr, libreFMErr error
	if p.lastFMConfigured() {
		lastFMErr = p.record()
	}
	if p.listenBrainzEnabled() {
		listenBrainzErr = p.recordListenBrainz()
	}
	if p.libreFMEnabled() {
		libreFMErr = p.recordLibreFM()
	}
	return errors.Join(lastFMErr, listenBrainzErr, libreFMErr)
}
