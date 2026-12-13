// Package apps matches the focused window against per-app rules: while a
// window of an application has the focus, the mouse uses that
// application's profile, and its lights may take a colour of their own.
//
// A rule names an application by its window class, as Hyprland reports it,
// such as firefox or steam_app_730. A * in the class stands for any run of
// characters, so steam_app_* covers every Steam game. A rule may also ask
// for a word in the window's title. Rules are tried in order; the first
// that matches wins.
package apps

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/karamble/logimarchy/hypr"
	"github.com/karamble/logimarchy/lighting"
)

// Window is the focused window, as Hyprland names it.
type Window = hypr.Window

// Rule is one application's settings.
type Rule struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
	// Class is the window class, with * for any run of characters.
	Class string `json:"class"`
	// Title, when set, has to appear in the window's title, in any case.
	Title string `json:"title,omitempty"`
	// Profile is the mouse profile to switch to, or 0 to leave it.
	Profile int `json:"profile,omitempty"`
	// Light, when set, is shown on every device while the rule holds,
	// over the lighting chosen for them, and written nowhere.
	Light *lighting.Effect `json:"light,omitempty"`
}

// Config is every rule, and what applies when none matches.
type Config struct {
	// Default is the profile for an application no rule names. With 0 the
	// mouse goes back to the profile it was on before a rule switched it.
	Default int    `json:"default,omitempty"`
	Rules   []Rule `json:"rules"`
}

// Limits on what the settings hold.
const (
	MaxRules   = 64
	MaxPattern = 128
)

// Set is a compiled Config.
type Set struct {
	cfg   Config
	rules []compiled
}

type compiled struct {
	rule  Rule
	class *regexp.Regexp
	title string
}

// Compile checks a configuration and prepares it for matching. profiles
// is how many profiles the mouse has, or 0 when no mouse is known.
func Compile(c Config, profiles int) (*Set, error) {
	if len(c.Rules) > MaxRules {
		return nil, fmt.Errorf("%d rules is more than the %d this program keeps", len(c.Rules), MaxRules)
	}
	if err := checkProfile(c.Default, profiles); err != nil {
		return nil, fmt.Errorf("other applications: %w", err)
	}
	s := &Set{cfg: c}
	for i, r := range c.Rules {
		name := r.Name
		if name == "" {
			name = r.Class
		}
		if name == "" {
			name = fmt.Sprintf("rule %d", i+1)
		}
		cls := strings.TrimSpace(r.Class)
		if cls == "" {
			return nil, fmt.Errorf("%s: a rule names an application by its window class", name)
		}
		if len(cls) > MaxPattern || len(r.Title) > MaxPattern || len(r.Name) > MaxPattern {
			return nil, fmt.Errorf("%s: a class, title or name is at most %d characters", name, MaxPattern)
		}
		if !utf8.ValidString(cls+r.Title+r.Name) || strings.ContainsFunc(cls+r.Title+r.Name, isControl) {
			return nil, fmt.Errorf("%s: a class, title or name is plain text", name)
		}
		if err := checkProfile(r.Profile, profiles); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if r.Light != nil {
			if _, err := r.Light.Params(); err != nil {
				return nil, fmt.Errorf("%s: %w", name, err)
			}
		}
		s.rules = append(s.rules, compiled{rule: r, class: glob(cls), title: strings.ToLower(r.Title)})
	}
	return s, nil
}

func checkProfile(p, profiles int) error {
	if p < 0 || p > 255 || (profiles > 0 && p > profiles) {
		return fmt.Errorf("there is no profile %d", p)
	}
	return nil
}

func isControl(r rune) bool { return r < 0x20 || r == 0x7f }

// glob turns a class with * into an anchored, case-blind pattern. Every
// other character stands for itself.
func glob(class string) *regexp.Regexp {
	parts := strings.Split(class, "*")
	for i, p := range parts {
		parts[i] = regexp.QuoteMeta(p)
	}
	return regexp.MustCompile("(?i)^" + strings.Join(parts, ".*") + "$")
}

// Config returns the configuration the set was compiled from.
func (s *Set) Config() Config { return s.cfg }

// Match returns the first rule that matches w, if any.
func (s *Set) Match(w Window) (Rule, bool) {
	if s == nil || w.Class == "" {
		return Rule{}, false
	}
	for _, c := range s.rules {
		if !c.class.MatchString(w.Class) {
			continue
		}
		if c.title != "" && !strings.Contains(strings.ToLower(w.Title), c.title) {
			continue
		}
		return c.rule, true
	}
	return Rule{}, false
}
