package scrobbler

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/BurntSushi/toml"
)

//go:embed default-rules.toml
var defaultRulesText string

//go:embed youtube-rules.toml
var youtubeRulesText string

var youtubePath = regexp.MustCompile(`(?i)^(https?://((www|m|music)\.)?(youtube\.com|youtu\.be)/|ytsearch[0-9]*:)`)

type ruleSpec struct {
	Name        string  `toml:"name"`
	Enabled     *bool   `toml:"enabled"`
	Type        string  `toml:"type"`
	Field       string  `toml:"field"`
	Source      string  `toml:"source"`
	Pattern     string  `toml:"pattern"`
	Replacement *string `toml:"replacement"`
	Artist      *string `toml:"artist"`
	Title       *string `toml:"title"`
	Repeat      bool    `toml:"repeat"`
	Stage       string  `toml:"stage"`
}
type rule struct {
	spec    ruleSpec
	pattern *regexp.Regexp
}
type ruleFile struct {
	Rules    []ruleSpec    `toml:"rule"`
	Profiles []profileSpec `toml:"profile"`
}
type profileSpec struct {
	Name        string     `toml:"name"`
	PathPattern string     `toml:"path_pattern"`
	UseDefaults *bool      `toml:"use_defaults"`
	Rules       []ruleSpec `toml:"rule"`
}
type ruleProfile struct {
	name        string
	pathPattern *regexp.Regexp
	useDefaults bool
	rules       []rule
}

func compileRuleFile(text string) ([]rule, []ruleProfile, error) {
	var file ruleFile
	metadata, err := toml.Decode(text, &file)
	if err != nil {
		return nil, nil, fmt.Errorf("invalid TOML: %w", err)
	}
	if unknown := metadata.Undecoded(); len(unknown) > 0 {
		return nil, nil, fmt.Errorf("unknown rule field %s", unknown[0])
	}
	if len(file.Profiles) > 100 {
		return nil, nil, fmt.Errorf("at most 100 profiles are allowed")
	}
	total := len(file.Rules)
	for _, p := range file.Profiles {
		total += len(p.Rules)
	}
	if total > 100 {
		return nil, nil, fmt.Errorf("at most 100 rules are allowed")
	}
	rules, err := compileRuleSpecs(file.Rules)
	if err != nil {
		return nil, nil, err
	}
	for _, r := range rules {
		if r.spec.Stage != "" {
			return nil, nil, fmt.Errorf("%s: stage is only available for profile rules", r.spec.Name)
		}
	}
	profiles := make([]ruleProfile, 0, len(file.Profiles))
	for i, spec := range file.Profiles {
		name := strings.TrimSpace(spec.Name)
		if name == "" {
			return nil, nil, fmt.Errorf("profile %d: name is required", i+1)
		}
		if len(spec.PathPattern) == 0 || len(spec.PathPattern) > 4096 {
			return nil, nil, fmt.Errorf("profile %s: path_pattern must contain 1 to 4096 bytes", name)
		}
		pattern, err := regexp.Compile(spec.PathPattern)
		if err != nil {
			return nil, nil, fmt.Errorf("profile %s: invalid path regex: %w", name, err)
		}
		profileRules, err := compileRuleSpecs(spec.Rules)
		if err != nil {
			return nil, nil, fmt.Errorf("profile %s: %w", name, err)
		}
		useDefaults := spec.UseDefaults == nil || *spec.UseDefaults
		profiles = append(profiles, ruleProfile{name: name, pathPattern: pattern, useDefaults: useDefaults, rules: profileRules})
	}
	return rules, profiles, nil
}
func compileRules(text string) ([]rule, error) {
	rules, _, err := compileRuleFile(text)
	return rules, err
}
func compileRuleSpecs(specs []ruleSpec) ([]rule, error) {
	rules := make([]rule, 0, len(specs))
	for i, s := range specs {
		label := strings.TrimSpace(s.Name)
		if label == "" {
			label = fmt.Sprintf("rule %d", i+1)
			s.Name = label
		}
		if s.Stage != "" && s.Stage != "before" && s.Stage != "after" {
			return nil, fmt.Errorf("%s: stage must be before or after", label)
		}
		if len(s.Pattern) == 0 || len(s.Pattern) > 4096 {
			return nil, fmt.Errorf("%s: pattern must contain 1 to 4096 bytes", label)
		}
		r, err := regexp.Compile(s.Pattern)
		if err != nil {
			return nil, fmt.Errorf("%s: invalid regex: %w", label, err)
		}
		switch s.Type {
		case "replace":
			if s.Field != "artist" && s.Field != "title" && s.Field != "album" {
				return nil, fmt.Errorf("%s: field must be artist, title or album", label)
			}
			if s.Replacement == nil {
				return nil, fmt.Errorf("%s: replacement is required", label)
			}
			if s.Source != "" || s.Artist != nil || s.Title != nil {
				return nil, fmt.Errorf("%s: extract options cannot be used with replace", label)
			}
		case "extract":
			if s.Source != "title" && s.Source != "artist" && s.Source != "album" {
				return nil, fmt.Errorf("%s: source must be artist, title or album", label)
			}
			if s.Artist == nil && s.Title == nil {
				return nil, fmt.Errorf("%s: set artist or title", label)
			}
			if s.Field != "" || s.Replacement != nil || s.Repeat {
				return nil, fmt.Errorf("%s: replace options cannot be used with extract", label)
			}
		default:
			return nil, fmt.Errorf("%s: type must be replace or extract", label)
		}
		rules = append(rules, rule{spec: s, pattern: r})
	}
	return rules, nil
}
func defaultRules() []rule {
	r, err := compileRules(defaultRulesText)
	if err != nil {
		panic(err)
	}
	return r
}
func youtubeRules() []rule {
	r, err := compileRules(youtubeRulesText)
	if err != nil {
		panic(err)
	}
	return r
}
func fieldValue(t track, name string) string {
	switch name {
	case "artist":
		return t.Artist
	case "title":
		return t.Title
	default:
		return t.Album
	}
}
func setField(t *track, name, value string) {
	value = strings.TrimSpace(value)
	if (name == "artist" || name == "title") && value == "" {
		return
	}
	if len(value) > 16384 {
		return
	}
	switch name {
	case "artist":
		t.Artist = value
	case "title":
		t.Title = value
	case "album":
		t.Album = value
	}
}
func applyRules(t track, rules []rule, trace bool) (track, []string) {
	t.Title = strings.TrimSpace(t.Title)
	t.Artist = strings.TrimSpace(t.Artist)
	t.Album = strings.TrimSpace(t.Album)
	var steps []string
	for _, r := range rules {
		if r.spec.Enabled != nil && !*r.spec.Enabled {
			if trace {
				steps = append(steps, fmt.Sprintf("%s: disabled", r.spec.Name))
			}
			continue
		}
		switch r.spec.Type {
		case "replace":
			previous := fieldValue(t, r.spec.Field)
			next := r.pattern.ReplaceAllString(previous, *r.spec.Replacement)
			// Repeat only while the text shrinks, avoiding unbounded replacements.
			if r.spec.Repeat {
				for i := 0; i < 31 && len(next) < len(previous); i++ {
					previous = next
					next = r.pattern.ReplaceAllString(previous, *r.spec.Replacement)
				}
			}
			setField(&t, r.spec.Field, next)
		case "extract":
			source := fieldValue(t, r.spec.Source)
			idx := r.pattern.FindStringSubmatchIndex(source)
			if idx != nil {
				artist, title := t.Artist, t.Title
				if r.spec.Artist != nil {
					artist = string(r.pattern.ExpandString(nil, *r.spec.Artist, source, idx))
				}
				if r.spec.Title != nil {
					title = string(r.pattern.ExpandString(nil, *r.spec.Title, source, idx))
				}
				// Extraction is atomic: never pair a new artist with an empty title.
				if strings.TrimSpace(artist) != "" && strings.TrimSpace(title) != "" && len(artist) <= 16384 && len(title) <= 16384 {
					setField(&t, "artist", artist)
					setField(&t, "title", title)
				}
			}
		}
		if trace {
			steps = append(steps, fmt.Sprintf("%s: artist=%q title=%q album=%q", r.spec.Name, t.Artist, t.Title, t.Album))
		}
	}
	return t, steps
}
func sanitizeTrack(t track) track { clean, _ := applyRules(t, defaultRules(), false); return clean }

const rulesStoreKey = "custom_rules"

func (p *pluginState) activateRules(rules []rule, profiles []ruleProfile) {
	p.customRules = rules
	p.profiles = profiles
	p.rules = append(defaultRules(), rules...)
	p.rulesError = ""
}

func (p *pluginState) loadRules() {
	p.activateRules(nil, nil)
	var content string
	if err := p.call("store.get", map[string]string{"key": rulesStoreKey}, &content); err != nil {
		p.rulesError = "cannot read saved rules: " + err.Error()
	} else if content == "" {
		if strings.TrimSpace(p.cfg["rules_file"]) != "" {
			p.log("warn", "Legacy rules_file is no longer read; import it with rules-set")
			p.message("import your custom rules with rules-set")
		}
		return
	} else if rules, profiles, err := compileRuleFile(content); err != nil {
		p.rulesError = err.Error()
	} else {
		p.activateRules(rules, profiles)
		return
	}
	p.log("warn", "Rules: "+p.rulesError+"; using default rules")
	p.message("rules file error; using defaults (see plugin logs)")
}

func (p *pluginState) setRules(raw json.RawMessage) (any, error) {
	var args []string
	if err := json.Unmarshal(raw, &args); err != nil || len(args) != 1 || strings.TrimSpace(args[0]) == "" {
		return nil, fmt.Errorf("usage: cliamp plugins call scrobbler rules-set <TOML text>")
	}
	rules, profiles, err := compileRuleFile(args[0])
	if err != nil {
		return nil, err
	}
	if err := p.call("store.set", map[string]any{"key": rulesStoreKey, "value": args[0]}, nil); err != nil {
		return nil, fmt.Errorf("cannot save rules: %w", err)
	}
	p.activateRules(rules, profiles)
	return "Custom rules saved and active", nil
}

func (p *pluginState) getRules() (any, error) {
	var content string
	if err := p.call("store.get", map[string]string{"key": rulesStoreKey}, &content); err != nil {
		return nil, err
	}
	return content, nil
}

func (p *pluginState) clearRules() (any, error) {
	if err := p.call("store.delete", map[string]string{"key": rulesStoreKey}, nil); err != nil {
		return nil, err
	}
	p.activateRules(nil, nil)
	return "Custom rules cleared; built-in rules are active", nil
}

// Profiles match the original track path, never the currently open provider pane.
func (p *pluginState) rulesFor(path string) ([]rule, string) {
	if path == "" {
		return p.rules, "default"
	}
	for _, profile := range p.profiles {
		if profile.pathPattern.MatchString(path) {
			var selected []rule
			for _, r := range profile.rules {
				if r.spec.Stage == "before" {
					selected = append(selected, r)
				}
			}
			if profile.useDefaults {
				if youtubePath.MatchString(path) {
					selected = append(selected, youtubeRules()...)
					selected = append(selected, p.customRules...)
				} else {
					selected = append(selected, p.rules...)
				}
			} else {
				selected = append(selected, p.customRules...)
			}
			for _, r := range profile.rules {
				if r.spec.Stage != "before" {
					selected = append(selected, r)
				}
			}
			return selected, profile.name
		}
	}
	if youtubePath.MatchString(path) {
		selected := append(youtubeRules(), p.customRules...)
		return selected, "YouTube (built-in)"
	}
	return p.rules, "default"
}
func (p *pluginState) previewRules(raw json.RawMessage) (any, error) {
	var args []string
	if err := json.Unmarshal(raw, &args); err != nil || len(args) < 2 || len(args) > 4 {
		return nil, fmt.Errorf("usage: cliamp plugins call scrobbler rules-test \"artist\" \"title\" [\"album\" [\"track path\"]]")
	}
	t := track{Artist: args[0], Title: args[1]}
	if len(args) >= 3 {
		t.Album = args[2]
	}
	if len(args) == 4 {
		t.Path = args[3]
	}
	activeRules, profile := p.rulesFor(t.Path)
	clean, steps := applyRules(t, activeRules, true)
	var out strings.Builder
	if p.rulesError != "" {
		fmt.Fprintf(&out, "Rules file error: %s; using defaults\n", p.rulesError)
	}
	fmt.Fprintf(&out, "Profile: %s\n", profile)
	fmt.Fprintf(&out, "Input: artist=%q title=%q album=%q\n", t.Artist, t.Title, t.Album)
	for _, step := range steps {
		fmt.Fprintln(&out, step)
	}
	fmt.Fprintf(&out, "Result: artist=%q title=%q album=%q", clean.Artist, clean.Title, clean.Album)
	return out.String(), nil
}
