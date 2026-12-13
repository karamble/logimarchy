package apps

import (
	"strings"
	"testing"

	"github.com/karamble/logimarchy/lighting"
)

func TestMatch(t *testing.T) {
	s, err := Compile(Config{Rules: []Rule{
		{ID: "docs", Class: "firefox", Title: "docs", Profile: 3},
		{ID: "web", Class: "Firefox", Profile: 2},
		{ID: "steam", Class: "steam_app_*", Profile: 4},
		{ID: "dots", Class: "com.mitchellh.ghostty", Profile: 5},
	}}, 5)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		w    Window
		want string
	}{
		{Window{Class: "firefox", Title: "Read the Docs"}, "docs"}, // first rule, title in any case
		{Window{Class: "firefox", Title: "news"}, "web"},           // class in any case
		{Window{Class: "steam_app_730", Title: "Counter-Strike"}, "steam"},
		{Window{Class: "steam_app_"}, "steam"},
		{Window{Class: "steam"}, ""},                     // * needs the rest of the class
		{Window{Class: "com.mitchellh.ghostty"}, "dots"}, // a dot is a dot
		{Window{Class: "comXmitchellhXghostty"}, ""},
		{Window{Class: "xfirefox"}, ""}, // the class is matched whole
		{Window{}, ""},
	} {
		r, ok := s.Match(tc.w)
		if got := map[bool]string{true: r.ID}[ok]; got != tc.want {
			t.Errorf("Match(%+v) = %q, want %q", tc.w, got, tc.want)
		}
	}
	var none *Set
	if _, ok := none.Match(Window{Class: "firefox"}); ok {
		t.Error("no rules matched something")
	}
}

func TestCompileErrors(t *testing.T) {
	for _, tc := range []struct {
		cfg  Config
		want string
	}{
		{Config{Rules: []Rule{{Profile: 1}}}, "window class"},
		{Config{Rules: []Rule{{Class: "a", Profile: 6}}}, "no profile 6"},
		{Config{Default: 9, Rules: []Rule{}}, "other applications"},
		{Config{Rules: []Rule{{Class: "a\nb"}}}, "plain text"},
		{Config{Rules: []Rule{{Class: strings.Repeat("a", MaxPattern+1)}}}, "at most"},
		{Config{Rules: []Rule{{Class: "a", Light: &lighting.Effect{Name: "sparkle"}}}}, "a"},
		{Config{Rules: make([]Rule, MaxRules+1)}, "more than"},
	} {
		if _, err := Compile(tc.cfg, 5); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("Compile(%+v) = %v, want an error mentioning %q", tc.cfg, err, tc.want)
		}
	}
	// Without a mouse the profile numbers cannot be checked against one.
	if _, err := Compile(Config{Rules: []Rule{{Class: "a", Profile: 9}}}, 0); err != nil {
		t.Errorf("with no mouse known: %v", err)
	}
}
