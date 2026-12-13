// Package xkb reads keyboard layouts from the system's XKB data, the same
// symbol files libxkbcommon compiles the desktop's keymap from, so any
// layout and variant the desktop is set to can be typed and drawn.
//
// It reads only what a layout says about the character keys: the main
// block, the key left of 1, the ISO key beside left Shift, and space. For
// each it keeps the first four levels, plain, Shift, AltGr and
// Shift+AltGr, of the first group, after following the file's includes
// the way xkbcomp merges them.
package xkb

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Names say which layout to read, as the desktop's settings name it.
type Names struct {
	Layout  string
	Variant string
	// Options are XKB options separated by commas. Only those that move
	// AltGr matter here.
	Options string
}

// Sym is what one level of a key types.
type Sym struct {
	// Char is the character, or for a dead key the accent its cap shows.
	Char rune
	// Dead marks a dead key: it types nothing by itself, and Spaced
	// followed by space. Spaced is zero when that is not known.
	Dead   bool
	Spaced rune
}

// Keymap is one layout's character keys.
type Keymap struct {
	// Name is the layout, with its variant in brackets when there is one.
	Name string
	// Level3 is whether the right Alt key selects the third and fourth
	// levels, as AltGr.
	Level3 bool
	// Keys holds four levels per key, by Linux key code.
	Keys map[uint16][4]Sym
}

// Roots lists where XKB data is looked for, in libxkbcommon's order: the
// user's own, then the system's.
func Roots() []string {
	var roots []string
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" && filepath.IsAbs(x) {
		roots = append(roots, filepath.Join(x, "xkb"))
	} else if home, err := os.UserHomeDir(); err == nil {
		roots = append(roots, filepath.Join(home, ".config", "xkb"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		roots = append(roots, filepath.Join(home, ".xkb"))
	}
	if x := os.Getenv("XKB_CONFIG_ROOT"); x != "" && filepath.IsAbs(x) {
		roots = append(roots, x)
	}
	return append(roots, "/usr/share/X11/xkb", "/usr/share/xkeyboard-config-2")
}

var namePart = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// ParseName splits "de(nodeadkeys)" into layout and variant.
func ParseName(s string) (layout, variant string, err error) {
	s = strings.TrimSpace(s)
	layout, rest, has := strings.Cut(s, "(")
	if has {
		var ok bool
		variant, ok = strings.CutSuffix(rest, ")")
		if !ok {
			return "", "", fmt.Errorf("xkb: %q is not a layout name", s)
		}
	}
	if !namePart.MatchString(layout) || (has && !namePart.MatchString(variant)) {
		return "", "", fmt.Errorf("xkb: %q is not a layout name", s)
	}
	return layout, variant, nil
}

// Load reads a layout from the first root that has it.
func Load(roots []string, n Names) (*Keymap, error) {
	if !namePart.MatchString(n.Layout) || (n.Variant != "" && !namePart.MatchString(n.Variant)) {
		return nil, fmt.Errorf("xkb: %q (%q) is not a layout name", n.Layout, n.Variant)
	}
	r := &reader{roots: roots, keys: map[uint16][4]Sym{}}
	if err := r.section(n.Layout, n.Variant, true, 0); err != nil {
		return nil, err
	}
	km := &Keymap{Name: n.Layout, Level3: r.level3, Keys: r.keys}
	if n.Variant != "" {
		km.Name += "(" + n.Variant + ")"
	}
	for _, opt := range strings.Split(n.Options, ",") {
		switch opt = strings.TrimSpace(opt); {
		case opt == "lv3:ralt_alt":
			km.Level3 = false
		case strings.HasPrefix(opt, "lv3:ralt_switch"):
			km.Level3 = true
		}
	}
	if len(km.Keys) == 0 {
		return nil, fmt.Errorf("xkb: the layout %s defines no character keys", km.Name)
	}
	return km, nil
}

// maxFile and maxDepth bound what a layout may make the reader do.
const (
	maxFile  = 1 << 20
	maxDepth = 16
)

type reader struct {
	roots  []string
	keys   map[uint16][4]Sym
	level3 bool
}

func (r *reader) read(file string) (string, error) {
	var firstErr error
	for _, root := range r.roots {
		f, err := os.Open(filepath.Join(root, "symbols", file))
		if err != nil {
			if firstErr == nil && !errors.Is(err, os.ErrNotExist) {
				firstErr = err
			}
			continue
		}
		b, err := io.ReadAll(io.LimitReader(f, maxFile+1))
		f.Close()
		if err != nil {
			return "", err
		}
		if len(b) > maxFile {
			return "", fmt.Errorf("xkb: symbols/%s is too long", file)
		}
		return string(b), nil
	}
	if firstErr != nil {
		return "", firstErr
	}
	return "", fmt.Errorf("xkb: no layout %q in %s", file, strings.Join(r.roots, ", "))
}

var header = regexp.MustCompile(`((?:[a-z_]+\s+)*)xkb_symbols\s+"([^"]*)"\s*\{`)

// section reads one xkb_symbols section of a file and merges its keys:
// over what is there already when override is set, under it when not.
func (r *reader) section(file, variant string, override bool, depth int) error {
	if depth > maxDepth {
		return fmt.Errorf("xkb: includes nest deeper than %d", maxDepth)
	}
	if file == "level3" && (variant == "" || strings.HasPrefix(variant, "ralt_switch")) {
		r.level3 = true
	}
	text, err := r.read(file)
	if err != nil {
		return err
	}
	text = stripComments(text)
	body, ok := findSection(text, variant)
	if !ok {
		return fmt.Errorf("xkb: no variant %q in symbols/%s", variant, file)
	}
	for _, st := range split(body, ';') {
		if err := r.statement(strings.TrimSpace(st), override, depth); err != nil {
			return err
		}
	}
	return nil
}

// statement reads one statement. An include ends at its closing quote with
// no semicolon, so whatever follows it, another include or a key, is read
// as a statement of its own.
func (r *reader) statement(st string, override bool, depth int) error {
	for st != "" {
		mode, rest := statementMode(st)
		switch {
		case strings.HasPrefix(rest, `"`):
			// include, augment, override or replace with a file list.
			end := strings.Index(rest[1:], `"`)
			if end < 0 {
				return nil
			}
			if err := r.includes(rest[:end+2], mode, override, depth); err != nil {
				return err
			}
			st = strings.TrimSpace(rest[end+2:])
		case strings.HasPrefix(rest, "key") && strings.Contains(rest, "{"):
			r.key(rest, mode != "augment" && override)
			return nil
		default:
			return nil
		}
	}
	return nil
}

// statementMode splits a leading include, augment, override or replace
// from a statement.
func statementMode(st string) (mode, rest string) {
	for _, m := range []string{"include", "augment", "override", "replace"} {
		if after, ok := strings.CutPrefix(st, m); ok && (after == "" || after[0] == ' ' || after[0] == '\t' || after[0] == '"' || after[0] == '\n') {
			return m, strings.TrimSpace(after)
		}
	}
	return "", st
}

// includes follows a quoted list such as "latin(type4)+level3(ralt_switch)".
// A part joined by | adds only what is missing, as augment does.
func (r *reader) includes(quoted, mode string, override bool, depth int) error {
	end := strings.Index(quoted[1:], `"`)
	if end < 0 {
		return nil
	}
	list := quoted[1 : end+1]
	join := '+'
	for list != "" {
		i := strings.IndexAny(list, "+|")
		part := list
		next := rune(0)
		if i >= 0 {
			part, next = list[:i], rune(list[i])
			list = list[i+1:]
		} else {
			list = ""
		}
		file, variant, err := ParseName(strings.TrimSpace(part))
		if err != nil {
			// A part this reader cannot name, such as one with a group
			// index, is left out rather than failing the layout.
			join = next
			continue
		}
		over := override && mode != "augment" && join != '|'
		if err := r.section(file, variant, over, depth+1); err != nil {
			return err
		}
		join = next
	}
	return nil
}

var symbolsItem = regexp.MustCompile(`(?i)^symbols\s*\[\s*group1\s*\]\s*=\s*\[`)

// key merges one key statement, such as key <AD01> { [ q, Q, at ] }.
func (r *reader) key(st string, override bool) {
	open := strings.Index(st, "<")
	shut := strings.Index(st, ">")
	brace := strings.Index(st, "{")
	if open < 0 || shut < open || brace < shut {
		return
	}
	code, ok := keyCodes[st[open+1:shut]]
	if !ok {
		return
	}
	body := st[brace+1:]
	if i := strings.LastIndex(body, "}"); i >= 0 {
		body = body[:i]
	}
	var list string
	for _, item := range split(body, ',') {
		item = strings.TrimSpace(item)
		if strings.HasPrefix(item, "[") {
			list = item
			break
		}
		if symbolsItem.MatchString(item) {
			list = item[strings.Index(item, "["):]
			break
		}
	}
	if list == "" {
		return
	}
	list = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(list), "["), "]")
	var levels [4]Sym
	for i, tok := range split(list, ',') {
		if i >= len(levels) {
			break
		}
		levels[i] = symbol(strings.TrimSpace(tok))
	}
	old := r.keys[code]
	for i := range levels {
		switch {
		case levels[i] == Sym{}:
		case override || old[i] == Sym{}:
			old[i] = levels[i]
		}
	}
	r.keys[code] = old
}

// symbol turns one keysym as a layout writes it into what it types.
func symbol(tok string) Sym {
	switch {
	case tok == "" || tok == "NoSymbol" || tok == "VoidSymbol" || strings.HasPrefix(tok, "{"):
		return Sym{}
	case strings.HasPrefix(tok, "dead_"):
		d, ok := deadKeys[tok]
		if !ok {
			return Sym{}
		}
		return Sym{Char: d.cap, Dead: true, Spaced: d.spaced}
	case len(tok) > 1 && tok[0] == 'U':
		if v, err := strconv.ParseUint(tok[1:], 16, 32); err == nil && printable(rune(v)) {
			return Sym{Char: rune(v)}
		}
		return Sym{}
	case strings.HasPrefix(tok, "0x"):
		v, err := strconv.ParseUint(tok[2:], 16, 32)
		if err != nil {
			return Sym{}
		}
		switch {
		case v >= 0x01000000:
			v -= 0x01000000
		case v >= 0x100:
			return Sym{}
		}
		if printable(rune(v)) {
			return Sym{Char: rune(v)}
		}
		return Sym{}
	}
	if r, ok := keysyms[tok]; ok {
		return Sym{Char: r}
	}
	return Sym{}
}

func printable(r rune) bool { return r >= 0x20 && r != 0x7f && r <= 0x10FFFF }

// deadKeys are the accents dead keys show, and what each types when space
// follows, from the Compose table every UTF-8 locale shares
// (/usr/share/X11/locale/en_US.UTF-8/Compose).
var deadKeys = map[string]struct{ cap, spaced rune }{
	"dead_grave":       {'`', '`'},
	"dead_acute":       {'´', '\''},
	"dead_circumflex":  {'^', '^'},
	"dead_tilde":       {'~', '~'},
	"dead_macron":      {'¯', '¯'},
	"dead_breve":       {'˘', '˘'},
	"dead_abovedot":    {'˙', '˙'},
	"dead_diaeresis":   {'¨', '"'},
	"dead_abovering":   {'˚', '°'},
	"dead_doubleacute": {'˝', '˝'},
	"dead_caron":       {'ˇ', 'ˇ'},
	"dead_cedilla":     {'¸', '¸'},
	"dead_ogonek":      {'˛', '˛'},
	"dead_currency":    {'¤', '¤'},
	"dead_stroke":      {'/', '/'},
	"dead_belowcomma":  {',', ','},
	"dead_greek":       {'µ', 'µ'},
}

// findSection returns the body of the named xkb_symbols section, or of the
// default one when variant is empty: the one marked default, else the
// first.
func findSection(text, variant string) (string, bool) {
	var first, def string
	var haveFirst, haveDef bool
	for _, m := range header.FindAllStringSubmatchIndex(text, -1) {
		flags := text[m[2]:m[3]]
		name := text[m[4]:m[5]]
		body, ok := braced(text, m[1])
		if !ok {
			continue
		}
		if variant != "" && name == variant {
			return body, true
		}
		if !haveFirst {
			first, haveFirst = body, true
		}
		if !haveDef && strings.Contains(" "+flags, " default ") {
			def, haveDef = body, true
		}
	}
	switch {
	case variant != "":
		return "", false
	case haveDef:
		return def, true
	default:
		return first, haveFirst
	}
}

// braced returns the text up to the brace that closes the one just before
// start.
func braced(text string, start int) (string, bool) {
	depth := 1
	quoted := false
	for i := start; i < len(text); i++ {
		switch c := text[i]; {
		case c == '"':
			quoted = !quoted
		case quoted:
		case c == '{':
			depth++
		case c == '}':
			depth--
			if depth == 0 {
				return text[start:i], true
			}
		}
	}
	return "", false
}

// split cuts s at sep where it is outside quotes, brackets and braces.
func split(s string, sep byte) []string {
	var out []string
	depth := 0
	quoted := false
	last := 0
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '"':
			quoted = !quoted
		case quoted:
		case c == '[' || c == '{' || c == '(':
			depth++
		case c == ']' || c == '}' || c == ')':
			depth--
		case c == sep && depth == 0:
			out = append(out, s[last:i])
			last = i + 1
		}
	}
	return append(out, s[last:])
}

// stripComments removes // and /* */ comments, keeping quoted text.
func stripComments(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	quoted := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"':
			quoted = !quoted
		case !quoted && c == '/' && i+1 < len(s) && s[i+1] == '/':
			for i < len(s) && s[i] != '\n' {
				i++
			}
			b.WriteByte('\n')
			continue
		case !quoted && c == '/' && i+1 < len(s) && s[i+1] == '*':
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				return b.String()
			}
			i += end + 3
			b.WriteByte(' ')
			continue
		case c == '\n':
			quoted = false
		}
		b.WriteByte(c)
	}
	return b.String()
}

// keyCodes maps XKB's names for the character keys to Linux key codes, as
// keycodes/evdev numbers them (less the 8 X adds).
var keyCodes = func() map[string]uint16 {
	m := map[string]uint16{"TLDE": 41, "BKSL": 43, "AC12": 43, "LSGT": 86, "SPCE": 57}
	for i := range 12 {
		m[fmt.Sprintf("AE%02d", i+1)] = uint16(2 + i)  // 1 to =
		m[fmt.Sprintf("AD%02d", i+1)] = uint16(16 + i) // Q to ]
	}
	for i := range 11 {
		m[fmt.Sprintf("AC%02d", i+1)] = uint16(30 + i) // A to '
	}
	for i := range 10 {
		m[fmt.Sprintf("AB%02d", i+1)] = uint16(44 + i) // Z to /
	}
	return m
}()

// Codes returns the key codes a keymap defines, in order.
func (k *Keymap) Codes() []uint16 {
	out := make([]uint16, 0, len(k.Keys))
	for c := range k.Keys {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
