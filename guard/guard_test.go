// Package guard holds the release guard.
//
// The marketplace refuses plugins that ship or expose instructions aimed at
// coding agents, flags privilege and installer wording in the files it scans,
// and a plugin can drift from its own manifest or its own binary without any
// build noticing. These tests walk the repository and fail when any of that
// reappears, so a release cannot regress into it.
package guard

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
)

// skipDirs are not part of a release. A failed lint leaves .lintroot behind
// with the Omarchy shell symlinked inside it.
var skipDirs = map[string]bool{
	".git":      true,
	"bin":       true,
	".lintroot": true,
}

// walk calls fn on every file in the release, with its path relative to the
// repository root.
func walk(t *testing.T, fn func(rel, path string, d os.DirEntry)) {
	t.Helper()
	root := ".."
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		fn(filepath.ToSlash(rel), path, d)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// forbiddenNames are filenames that are an instruction channel by convention,
// whatever they contain.
var forbiddenNames = []string{
	"agents.md",
	"skill.md",
	"claude.md",
	"agent.md",
}

// forbiddenDirs are the roots a plugin must never write to or vendor.
var forbiddenDirs = []string{
	".claude",
	".agents",
	"skills",
}

// directive matches prose addressed to an agent rather than to a person.
//
// The phrases are assembled from fragments so this file does not match itself.
var directive = regexp.MustCompile(`(?i)` + strings.Join([]string{
	`for cod` + `ing agents`,
	`you are an ` + `agent`,
	`before ` + `acting`,
	`the ` + `agent must`,
	`instructions for ` + `agents`,
	`agent-` + `facing guide`,
	`guide an ` + `agent`,
	`an ` + `agent reads`,
	`print the ` + `guide`,
}, "|"))

// embedMarkdown catches a Go file embedding markdown into a binary, which is
// how a printed guide survives a deleted file.
var embedMarkdown = regexp.MustCompile(`go:embed\s+\S*\.md`)

// frontMatter catches a leading YAML block with a name and description, which
// is the shape that makes a markdown file auto-load as a skill.
var frontMatter = regexp.MustCompile(`(?s)\A---\r?\n.*?\bname:.*?\bdescription:.*?\r?\n---`)

func TestNoAgentInstructionSurface(t *testing.T) {
	self, err := filepath.Abs("guard_test.go")
	if err != nil {
		t.Fatal(err)
	}
	walk(t, func(rel, path string, d os.DirEntry) {
		for part := range strings.SplitSeq(rel, "/") {
			for _, bad := range forbiddenDirs {
				if strings.EqualFold(part, bad) {
					t.Errorf("%s: a plugin must not ship a %s directory", rel, bad)
				}
			}
		}
		abs, err := filepath.Abs(path)
		if err != nil {
			t.Fatal(err)
		}
		if abs == self {
			return
		}
		name := strings.ToLower(d.Name())
		if slices.Contains(forbiddenNames, name) {
			t.Errorf("%s: %s is an agent instruction channel", rel, name)
		}
		switch filepath.Ext(name) {
		case ".md", ".go", ".qml", ".json", ".txt":
		default:
			return
		}
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		text := string(body)
		if m := directive.FindString(text); m != "" {
			t.Errorf("%s: reads as an instruction to an agent (%q)", rel, m)
		}
		if m := embedMarkdown.FindString(text); m != "" {
			t.Errorf("%s: embeds markdown into a binary (%q)", rel, m)
		}
		if frontMatter.MatchString(text) {
			t.Errorf("%s: has skill front matter", rel)
		}
	})
}

// scannedExt are the extensions the marketplace's security scan reads. Go
// sources, JSON, markdown and udev rules are not among them; the root README
// always is. This mirrors scripts/security-baseline-scope.mjs in the
// marketplace repository.
var scannedExt = map[string]bool{
	".bash": true, ".cjs": true, ".desktop": true, ".fish": true, ".js": true,
	".lua": true, ".mjs": true, ".pl": true, ".py": true, ".qml": true,
	".rb": true, ".service": true, ".sh": true, ".sudoers": true, ".toml": true,
	".yaml": true, ".yml": true, ".zsh": true,
}

// scanSkipsDir are directories the scan leaves out wherever they appear.
var scanSkipsDir = map[string]bool{
	".github": true, "coverage": true, "docs": true, "fixtures": true,
	"node_modules": true, "spec": true, "specs": true, "test": true, "tests": true,
}

// scanned reports whether the marketplace scan reads the file at rel.
func scanned(rel string) bool {
	parts := strings.Split(strings.ToLower(rel), "/")
	if len(parts) == 1 && strings.HasPrefix(parts[0], "readme") {
		return true
	}
	for _, dir := range parts[:len(parts)-1] {
		if scanSkipsDir[dir] {
			return false
		}
	}
	base := parts[len(parts)-1]
	ext := ""
	if i := strings.LastIndex(base, "."); i > 0 {
		ext = base[i:]
	}
	if scannedExt[ext] {
		return true
	}
	if (parts[0] == "bin" || parts[0] == "scripts") && ext == "" {
		return true
	}
	return installerName.MatchString(base)
}

// privileged matches the wording the scan reads as the plugin asking for
// privilege or managing services. Commands of that kind belong in docs/,
// which the scan leaves out.
//
// Assembled from fragments so this file does not match itself.
var privileged = regexp.MustCompile(`(?i)\b(` + strings.Join([]string{
	`su` + `do`,
	`pk` + `exec`,
	`system` + `ctl`,
	`systemd` + `-run`,
}, "|") + `)\b`)

// installerName matches a path the scan reads as an installer.
var installerName = regexp.MustCompile(`(?i)(install|installer|setup|uninstall)`)

// TestNothingTheScanFlags keeps privilege wording and installer-shaped paths
// out of every file the marketplace scan reads. The plugin needs one udev
// rule installed by hand; the commands for that live in docs/, which the scan
// leaves out, and the panel points at them.
func TestNothingTheScanFlags(t *testing.T) {
	// The scanner's own rules, checked against what it is documented to do,
	// so a drift in this mirror fails here rather than passing everything.
	for rel, want := range map[string]bool{
		"README.md": true, "Panel.qml": true, "docs/FAQ.md": false,
		".github/workflows/ci.yml": false, "views/x.qml": true, "manifest.json": false,
		"cmd/logimarchy/main.go": false, "scripts/run": true, "tools/setup-helper.go": true,
	} {
		if got := scanned(rel); got != want {
			t.Errorf("scanned(%q) = %v, want %v", rel, got, want)
		}
	}

	walk(t, func(rel, path string, d os.DirEntry) {
		if !scanned(rel) {
			return
		}
		if installerName.MatchString(filepath.Base(rel)) {
			t.Errorf("%s: the scan reads a file named like this as an installer", rel)
		}
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if m := privileged.FindString(string(body)); m != "" {
			t.Errorf("%s: says %q, which the scan reads as asking for privilege; move it to docs/", rel, m)
		}
	})
}

// TestNoLongDashes keeps em and en dashes out of the repository, the house
// style for everything a person reads here.
func TestNoLongDashes(t *testing.T) {
	walk(t, func(rel, path string, d os.DirEntry) {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		text := string(body)
		if strings.ContainsRune(text, '\u2014') || strings.ContainsRune(text, '\u2013') {
			t.Errorf("%s: contains an em or en dash", rel)
		}
	})
}

var (
	manifestVersion = regexp.MustCompile(`"version"\s*:\s*"([^"]+)"`)
	makefileVersion = regexp.MustCompile(`(?m)^VERSION\s*\?=\s*(\S+)`)
)

// TestVersionsAgree keeps the places a version lives from drifting. The
// marketplace shows the manifest's version and the Makefile stamps the
// binary's.
func TestVersionsAgree(t *testing.T) {
	manifest, err := os.ReadFile("../manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	m := manifestVersion.FindSubmatch(manifest)
	if m == nil {
		t.Fatal("manifest.json has no version field")
	}
	makefile, err := os.ReadFile("../Makefile")
	if err != nil {
		t.Fatal(err)
	}
	mk := makefileVersion.FindSubmatch(makefile)
	if mk == nil {
		t.Fatal("the Makefile has no VERSION")
	}
	if string(m[1]) != string(mk[1]) {
		t.Errorf("manifest.json says %q, the Makefile says %q", m[1], mk[1])
	}
}

// TestRebuildPromptIsDistinctFromFirstBuild pins the two states apart.
//
// omarchy plugin update fast-forwards the checkout and never compiles, so the
// panel has to notice that its helper predates its source. A first build only
// compiles, because the service starts the daemon once the binary appears. A
// rebuild must also restart the shell, because the daemon the shell already
// started keeps running the old binary otherwise.
func TestRebuildPromptIsDistinctFromFirstBuild(t *testing.T) {
	panel, err := os.ReadFile(filepath.Join("..", "Panel.qml"))
	if err != nil {
		t.Fatal(err)
	}
	source := string(panel)
	for _, want := range []string{
		`"-newer", root.helperPath`,
		"property bool helperStale",
		"function runBuild()",
		"function runRebuild()",
	} {
		if !strings.Contains(source, want) {
			t.Errorf("Panel.qml no longer contains %q", want)
		}
	}

	body := func(name string) string {
		i := strings.Index(source, "function "+name+"()")
		if i < 0 {
			return ""
		}
		rest := source[i:]
		return rest[:strings.Index(rest, "\n  }")]
	}
	if !strings.Contains(body("runRebuild"), "root.restarter") {
		t.Error("runRebuild does not restart the shell, so the old daemon keeps running")
	}
	if strings.Contains(body("runBuild"), "root.restarter") {
		t.Error("runBuild restarts the shell, which a first build never needs")
	}

	probe := source[strings.Index(source, "id: stalenessProbe"):]
	probe = probe[:strings.Index(probe, "stdout:")]
	if strings.Contains(probe, "*.qml") {
		t.Error("the staleness probe counts QML, which never needs compiling")
	}
	if !strings.Contains(probe, `"-not", "-name", "*_test.go"`) {
		t.Error("the staleness probe counts test files, which never reach the binary")
	}
}

var (
	caseLabel  = regexp.MustCompile(`case\s+((?:"[a-z][a-z0-9.-]*"\s*,?\s*)+):`)
	quotedWord = regexp.MustCompile(`"([a-z][a-z0-9.-]*)"`)
	comment    = regexp.MustCompile(`(?m)^\s*//.*$`)
	// An argv array that runs the helper names the verb right after it.
	argvCall = regexp.MustCompile(`helperPath\s*,\s*"([a-z][a-z0-9-]*)"`)
	// A request to the daemon names the op as its first argument, whether it
	// goes straight to the service or through the panel's control helper.
	requestCall = regexp.MustCompile(`(?:request|control)\(\s*"([a-z][a-z0-9.]*)"`)
)

// switchCases returns the quoted labels of the switch that opens with open in
// file, up to its default case.
func switchCases(t *testing.T, file, open string) map[string]bool {
	t.Helper()
	src, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	start := strings.Index(text, open)
	if start < 0 {
		t.Fatalf("%s: no %q, the dispatch pattern has drifted", file, open)
	}
	text = text[start:]
	if end := strings.Index(text, "\n\tdefault:"); end >= 0 {
		text = text[:end]
	}
	known := map[string]bool{}
	for _, m := range caseLabel.FindAllStringSubmatch(text, -1) {
		for _, w := range quotedWord.FindAllStringSubmatch(m[1], -1) {
			known[w[1]] = true
		}
	}
	if len(known) == 0 {
		t.Fatalf("%s: found no cases, the dispatch pattern has drifted", file)
	}
	return known
}

// qmlCalls returns every match of re across the plugin's QML, comments
// removed, keyed by the file it was found in.
func qmlCalls(t *testing.T, re *regexp.Regexp) map[string][]string {
	t.Helper()
	calls := map[string][]string{}
	walk(t, func(rel, path string, d os.DirEntry) {
		if filepath.Ext(rel) != ".qml" {
			return
		}
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		text := comment.ReplaceAllString(string(body), "")
		for _, m := range re.FindAllStringSubmatch(text, -1) {
			calls[rel] = append(calls[rel], m[1])
		}
	})
	return calls
}

// TestQMLVerbsExist fails when the QML runs a command the binary does not
// implement. Deleting a verb and leaving the button that calls it is silent:
// the panel still builds and lints, and the failure only shows as an error.
func TestQMLVerbsExist(t *testing.T) {
	known := switchCases(t, "../cmd/logimarchy/main.go", "switch cmd {")
	for file, verbs := range qmlCalls(t, argvCall) {
		for _, v := range verbs {
			if !known[v] {
				t.Errorf("%s: runs %q, which logimarchy does not implement", file, v)
			}
		}
	}
}

// TestQMLOpsExist is the same check for requests the panel sends the daemon.
func TestQMLOpsExist(t *testing.T) {
	known := switchCases(t, "../daemon/daemon.go", "switch op {")
	for file, ops := range qmlCalls(t, requestCall) {
		for _, op := range ops {
			if !known[op] {
				t.Errorf("%s: requests %q, which the daemon does not answer", file, op)
			}
		}
	}
}

// outbound lists, per package, the symbols that open a connection outward.
// Serving on a listener is fine; dialling is not, outside the files allowed
// to.
var outbound = map[string][]string{
	"net/http":   {"Get", "Head", "Post", "PostForm", "NewRequest", "NewRequestWithContext", "DefaultClient", "DefaultTransport", "Client", "Transport"},
	"net":        {"Dial", "DialTimeout", "DialTCP", "DialUDP", "DialIP", "DialUnix", "Dialer"},
	"crypto/tls": {"Dial", "DialWithDialer", "Dialer"},
}

// outboundFiles are the only files that may use them: the command line's
// client for the daemon's unix socket in the config directory, and the
// request to Hyprland's unix socket in the session's runtime directory.
// Nothing in the helper reaches the network.
var outboundFiles = []string{
	"cmd/logimarchy/client.go",
	"hypr/hypr.go",
}

// buildIgnored reports a file the build leaves out, such as a generator run
// by hand, which is not part of the helper.
func buildIgnored(t *testing.T, path string) bool {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.SplitSeq(string(body), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "package ") {
			return false
		}
		if line == "//go:build ignore" {
			return true
		}
	}
	return false
}

// TestOutboundNetworkIsConfined walks every Go file in the build as syntax,
// resolves import aliases, and fails when a dialling symbol appears outside
// the files allowed to.
func TestOutboundNetworkIsConfined(t *testing.T) {
	hits := map[string][]string{}
	walk(t, func(rel, path string, d os.DirEntry) {
		if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") || buildIgnored(t, path) {
			return
		}
		if uses := outboundUses(t, path); len(uses) > 0 {
			hits[rel] = uses
		}
	})
	allowed := map[string]bool{}
	for _, file := range outboundFiles {
		allowed[file] = true
		if len(hits[file]) == 0 {
			t.Errorf("%s opens no connection: the file or the detector has drifted", file)
		}
	}
	for file, uses := range hits {
		if !allowed[file] {
			t.Errorf("%s reaches outward through %s", file, strings.Join(uses, ", "))
		}
	}
}

// outboundUses parses one file and reports each dialling symbol it names,
// through whatever alias the package was imported under.
func outboundUses(t *testing.T, file string) []string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("%s: %v", file, err)
	}
	aliases := map[string]string{}
	var uses []string
	for _, imp := range f.Imports {
		pkg := strings.Trim(imp.Path.Value, `"`)
		if _, watched := outbound[pkg]; !watched {
			continue
		}
		name := pkg[strings.LastIndex(pkg, "/")+1:]
		if imp.Name != nil {
			name = imp.Name.Name
		}
		switch name {
		case ".":
			uses = append(uses, "a dot import of "+pkg)
		case "_":
		default:
			aliases[name] = pkg
		}
	}
	if len(aliases) == 0 {
		return uses
	}
	seen := map[string]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		id, ok := sel.X.(*ast.Ident)
		if !ok {
			return true
		}
		pkg, ok := aliases[id.Name]
		if !ok {
			return true
		}
		if slices.Contains(outbound[pkg], sel.Sel.Name) {
			use := id.Name + "." + sel.Sel.Name
			if !seen[use] {
				seen[use] = true
				uses = append(uses, use)
			}
		}
		return true
	})
	sort.Strings(uses)
	return uses
}
