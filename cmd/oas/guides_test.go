package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The guides in docs/guides say how to get something done with oas, step by step; the site renders them at
// /docs/guides from web/lib/docs/guides.json, which TestGuides writes from them with -update. TestGuides holds every
// command they run to the CLI reference, web/lib/docs/cli.json, which TestCLIDocs holds to the CLI; TestGuidesRehearse
// runs them and holds every output they show to what oas prints.

var (
	guidesSrc  = filepath.Join("..", "..", "docs", "guides")
	guidesCopy = filepath.Join("..", "..", "web", "lib", "docs", "guides.json")
)

// machineHomes are the machines a guide's blocks run on, each with the home the guides' outputs show for it.
var machineHomes = map[string]string{"you": "/home/ada", "member": "/home/sam", "server": "/root", "witness": "/root",
	"standby": "/root", "index": "/root"}

// The guides as the site reads them.
type (
	guideDoc struct {
		Generator string  `json:"generator"`
		Guides    []guide `json:"guides"`
	}
	guide struct {
		Slug     string     `json:"slug"`
		Title    string     `json:"title"`
		Summary  string     `json:"summary"`
		Audience string     `json:"audience"`
		Minutes  int        `json:"minutes"`
		Needs    []string   `json:"needs"`
		Intro    []string   `json:"intro"`
		Vars     []guideVar `json:"vars,omitempty"`
		// Machines names the machines its blocks run on where the guide calls them other than the site does.
		Machines []guideVar  `json:"machines,omitempty"`
		Steps    []guideStep `json:"steps"`
		Next     []string    `json:"next,omitempty"`
		// Commands are the reference pages of the oas commands it runs, in the order it first runs them.
		Commands []string `json:"commands"`
		// Checked counts the oas commands the test held to the reference, and the outputs the rehearsal reproduced.
		Checked guideChecked `json:"checked"`
	}
	guideVar struct {
		// Value is the example the guide's commands use, which a reader may replace with their own.
		Value string `json:"value"`
		Label string `json:"label"`
		// Kind is "text" for words that go only inside a here-document, which the front matter quotes, and "printed"
		// for a value an earlier step prints, which the reader can't choose; a name otherwise.
		Kind string `json:"kind,omitempty"`
	}
	guideStep struct {
		ID       string      `json:"id"`
		Title    string      `json:"title"`
		Body     []guidePart `json:"body"`
		Fixes    []guideFix  `json:"fixes,omitempty"`
		Commands []string    `json:"commands,omitempty"`
	}
	// guidePart is one of a paragraph, a note, a list or a block of commands.
	guidePart struct {
		P    string     `json:"p,omitempty"`
		Note string     `json:"note,omitempty"`
		List []string   `json:"list,omitempty"`
		Code *guideCode `json:"code,omitempty"`
	}
	guideCode struct {
		Lang string `json:"lang"`
		// On is the machine it runs on: server, you, or another a guide names.
		On     string       `json:"on,omitempty"`
		Text   string       `json:"text"`
		Output *guideOutput `json:"output,omitempty"`
		// rehearse holds the directives the rehearsal reads before running the block.
		rehearse []string
		line     int
	}
	guideOutput struct {
		Text string `json:"text"`
		// Checked: the rehearsal runs the block and holds this to what it prints. A sample is another tool's output.
		Checked bool `json:"checked"`
		line    int
	}
	guideFix struct {
		When string `json:"when"`
		Do   string `json:"do"`
	}
	guideChecked struct {
		Commands int `json:"commands"`
		Outputs  int `json:"outputs"`
	}
)

var (
	stepHead  = regexp.MustCompile(`^## (.+?) \{#([a-z0-9]+(?:-[a-z0-9]+)*)\}$`)
	fixHead   = "### If it doesn't work"
	fixItem   = regexp.MustCompile(`^- \*\*([^*]+)\*\*: (.+)$`)
	directive = regexp.MustCompile(`^<!-- rehearse: (.+) -->$`)
	slugRe    = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
	inlineRe  = regexp.MustCompile("`([^`]+)`")
	linkRe    = regexp.MustCompile(`\[([^\]]+)\]\(([^)\s]+)\)`)
	// exampleURL is an address of one of the services a guide runs, under the names kept for examples.
	exampleURL = regexp.MustCompile(`^https://[a-z0-9.-]+\.example\.(org|net)(/|$)`)
	// flagNamed is a flag the guides' text names on its own, with or without a value.
	flagNamed = regexp.MustCompile(`^--([a-z][a-z0-9-]*)(=\S*)?$`)
	// placeholder is a word in angle brackets, which a reader can't run as it is.
	placeholder = regexp.MustCompile(`<[a-z][a-z -]*>`)
)

// parseGuide reads one guide's Markdown: front matter (with the examples a reader may replace: vars, a quoted one words
// rather than a name, and printed, the values earlier steps print), an introduction, then steps under
// "## Title {#id}", each of
// paragraphs, notes ("> "), lists ("- "), fenced commands ("```sh on=server") each optionally followed by what they
// print ("```output", or "```output sample" for another tool's), and an "### If it doesn't work" list of
// "- **When**: what to do".
func parseGuide(slug string, raw []byte) (guide, error) {
	g := guide{Slug: slug}
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	fail := func(n int, f string, a ...any) (guide, error) {
		return g, fmt.Errorf("%s.md:%d: %s", slug, n+1, fmt.Sprintf(f, a...))
	}
	if len(lines) == 0 || lines[0] != "---" {
		return fail(0, "a guide starts with front matter between --- lines")
	}
	i := 1
	var listKey string
	for ; i < len(lines) && lines[i] != "---"; i++ {
		l := lines[i]
		if item, ok := strings.CutPrefix(l, "- "); ok {
			switch listKey {
			case "needs":
				g.Needs = append(g.Needs, item)
			case "vars", "printed", "machines":
				v, label, ok := strings.Cut(item, " = ")
				if !ok {
					return fail(i, "a %s item is `- <value> = <what it is>`", listKey)
				}
				switch {
				case listKey == "machines":
					g.Machines = append(g.Machines, guideVar{Value: v, Label: label})
				case listKey == "printed":
					g.Vars = append(g.Vars, guideVar{Value: v, Label: label, Kind: "printed"})
				case len(v) > 2 && v[0] == '"' && v[len(v)-1] == '"':
					g.Vars = append(g.Vars, guideVar{Value: v[1 : len(v)-1], Label: label, Kind: "text"})
				default:
					g.Vars = append(g.Vars, guideVar{Value: v, Label: label})
				}
			default:
				return fail(i, "a list item outside needs, vars, printed or machines")
			}
			continue
		}
		key, val, ok := strings.Cut(l, ":")
		if !ok {
			return fail(i, "front matter is key: value")
		}
		val = strings.TrimSpace(val)
		listKey = ""
		switch key {
		case "title":
			g.Title = val
		case "summary":
			g.Summary = val
		case "audience":
			g.Audience = val
		case "minutes":
			n, err := strconv.Atoi(val)
			if err != nil || n <= 0 {
				return fail(i, "minutes is a whole number")
			}
			g.Minutes = n
		case "next":
			for _, s := range strings.Split(val, ",") {
				g.Next = append(g.Next, strings.TrimSpace(s))
			}
		case "needs", "vars", "printed", "machines":
			listKey = key
		default:
			return fail(i, "unknown front matter key %q", key)
		}
	}
	if i == len(lines) {
		return fail(0, "the front matter never ends")
	}
	if g.Title == "" || g.Summary == "" || g.Audience == "" || g.Minutes == 0 || len(g.Needs) == 0 {
		return fail(0, "a guide needs a title, a summary, an audience, minutes and what it needs")
	}

	var step *guideStep
	var para []string
	var pending []string
	var last *guideCode
	inFixes := false
	addPart := func(p guidePart) {
		if step == nil {
			if p.P == "" {
				return
			}
			g.Intro = append(g.Intro, p.P)
			return
		}
		step.Body = append(step.Body, p)
	}
	flush := func() {
		if len(para) > 0 {
			addPart(guidePart{P: strings.Join(para, " ")})
			para = nil
		}
	}
	for i++; i < len(lines); i++ {
		l := lines[i]
		switch {
		case strings.HasPrefix(l, "## "):
			flush()
			m := stepHead.FindStringSubmatch(l)
			if m == nil {
				return fail(i, "a step is `## Title {#id}`, its id lowercase words and dashes")
			}
			g.Steps = append(g.Steps, guideStep{ID: m[2], Title: m[1]})
			step, last, inFixes = &g.Steps[len(g.Steps)-1], nil, false
		case strings.HasPrefix(l, "### "):
			flush()
			if l != fixHead || step == nil {
				return fail(i, "the only subheading is %q, inside a step", fixHead)
			}
			inFixes, last = true, nil
		case strings.HasPrefix(l, "```"):
			flush()
			info := strings.Fields(strings.TrimPrefix(l, "```"))
			start := i
			var body []string
			for i++; i < len(lines) && lines[i] != "```"; i++ {
				body = append(body, lines[i])
			}
			if i == len(lines) {
				return fail(start, "a fence that never closes")
			}
			if len(info) == 0 || step == nil || inFixes {
				return fail(start, "a fenced block names its kind (sh, ps or output) and sits in a step's body")
			}
			text := strings.Join(body, "\n")
			switch info[0] {
			case "output":
				if last == nil || last.Output != nil {
					return fail(start, "an output block follows the commands that print it")
				}
				sample := len(info) > 1 && info[1] == "sample"
				if len(info) > 2 || len(info) == 2 && !sample {
					return fail(start, "an output block is ```output, or ```output sample for another tool's")
				}
				last.Output = &guideOutput{Text: text, Checked: !sample, line: start + 1}
			case "sh", "ps":
				c := &guideCode{Lang: info[0], Text: text, rehearse: pending, line: start + 1}
				pending = nil
				for _, a := range info[1:] {
					v, ok := strings.CutPrefix(a, "on=")
					if !ok || v == "" {
						return fail(start, "a code block takes on=<machine> and nothing else")
					}
					c.On = v
				}
				if _, ok := machineHomes[c.On]; !ok {
					return fail(start, "say which machine a block runs on, one of the rehearsal's: ```sh on=server")
				}
				addPart(guidePart{Code: c})
				last = c
			default:
				return fail(start, "unknown block kind %q", info[0])
			}
		case directive.MatchString(l):
			flush()
			pending = append(pending, directive.FindStringSubmatch(l)[1])
		case strings.HasPrefix(l, "> "):
			flush()
			note := []string{strings.TrimPrefix(l, "> ")}
			for i+1 < len(lines) && strings.HasPrefix(lines[i+1], "> ") {
				i++
				note = append(note, strings.TrimPrefix(lines[i], "> "))
			}
			addPart(guidePart{Note: strings.Join(note, " ")})
			last = nil
		case strings.HasPrefix(l, "- "):
			flush()
			var items []string
			for ; i < len(lines) && (strings.HasPrefix(lines[i], "- ") || strings.HasPrefix(lines[i], "  ") && len(items) > 0); i++ {
				if strings.HasPrefix(lines[i], "- ") {
					items = append(items, strings.TrimPrefix(lines[i], "- "))
				} else {
					items[len(items)-1] += " " + strings.TrimSpace(lines[i])
				}
			}
			i--
			if inFixes {
				for _, it := range items {
					m := fixItem.FindStringSubmatch("- " + it)
					if m == nil {
						return fail(i, "a fix is `- **When this happens**: what to do`")
					}
					step.Fixes = append(step.Fixes, guideFix{When: strings.TrimSuffix(m[1], ":"), Do: m[2]})
				}
				continue
			}
			if step == nil {
				return fail(i, "a list before the first step")
			}
			addPart(guidePart{List: items})
			last = nil
		case strings.TrimSpace(l) == "":
			flush()
		default:
			if inFixes {
				return fail(i, "after %q, only fixes", fixHead)
			}
			para = append(para, strings.TrimSpace(l))
			last = nil
		}
	}
	flush()
	if len(pending) > 0 {
		return fail(len(lines)-1, "a rehearse directive with no block after it")
	}
	if len(g.Steps) == 0 {
		return fail(0, "a guide has steps")
	}
	return g, nil
}

// readGuides reads every guide in docs/guides, in the order its index file names them.
func readGuides(t *testing.T) []guide {
	t.Helper()
	order, err := os.ReadFile(filepath.Join(guidesSrc, "ORDER"))
	if err != nil {
		t.Fatal(err)
	}
	var out []guide
	seen := map[string]bool{}
	for _, slug := range strings.Fields(string(order)) {
		raw, err := os.ReadFile(filepath.Join(guidesSrc, slug+".md"))
		if err != nil {
			t.Fatalf("ORDER names %s, which isn't a guide: %v", slug, err)
		}
		g, err := parseGuide(slug, raw)
		if err != nil {
			t.Fatal(err)
		}
		seen[slug] = true
		out = append(out, g)
	}
	files, _ := filepath.Glob(filepath.Join(guidesSrc, "*.md"))
	for _, f := range files {
		if slug := strings.TrimSuffix(filepath.Base(f), ".md"); slug != "README" && !seen[slug] {
			t.Errorf("docs/guides/%s.md isn't in ORDER, so the site wouldn't show it", slug)
		}
	}
	readme, _ := os.ReadFile(filepath.Join(guidesSrc, "README.md"))
	for _, g := range out {
		if !strings.Contains(string(readme), "("+g.Slug+".md)") {
			t.Errorf("docs/guides/README.md doesn't list %s", g.Slug)
		}
	}
	return out
}

// readReference reads the site's CLI reference, which TestCLIDocs holds to the CLI.
func readReference(t *testing.T) docRef {
	t.Helper()
	raw, err := os.ReadFile(docsCopy)
	if err != nil {
		t.Fatal(err)
	}
	var ref docRef
	if err := json.Unmarshal(raw, &ref); err != nil {
		t.Fatal(err)
	}
	return ref
}

// shellCmd is one simple command of a block: its words, quotes taken off and redirections left out.
type shellCmd struct {
	words []string
	// heredoc is the text a here-document gives the command, and file where a redirection writes its output.
	heredoc, file string
	hasHeredoc    bool
}

// shellLine splits a logical line into its simple commands at |, &&, || and ;, as a POSIX shell would.
func shellLine(s string) []shellCmd {
	var out []shellCmd
	var cur shellCmd
	var w strings.Builder
	inWord, quote := false, byte(0)
	redirect := ""
	end := func() {
		if !inWord {
			return
		}
		word := w.String()
		w.Reset()
		inWord = false
		switch redirect {
		case ">", ">>":
			cur.file = word
		case "<":
		default:
			cur.words = append(cur.words, word)
		}
		redirect = ""
	}
	next := func() {
		end()
		if len(cur.words) > 0 || cur.hasHeredoc {
			out = append(out, cur)
		}
		cur = shellCmd{}
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote == '\'':
			if c == '\'' {
				quote = 0
			} else {
				w.WriteByte(c)
			}
		case quote == '"':
			if c == '"' {
				quote = 0
			} else if c == '\\' && i+1 < len(s) && strings.IndexByte(`"\$`+"`", s[i+1]) >= 0 {
				i++
				w.WriteByte(s[i])
			} else {
				w.WriteByte(c)
			}
		case c == '\'' || c == '"':
			quote, inWord = c, true
		case c == '\\' && i+1 < len(s):
			i++
			w.WriteByte(s[i])
			inWord = true
		case c == ' ' || c == '\t':
			end()
		case c == '#' && !inWord:
			next()
			return out
		case strings.HasPrefix(s[i:], "&&") || strings.HasPrefix(s[i:], "||"):
			i++
			next()
		case c == '|' || c == ';':
			next()
		case strings.HasPrefix(s[i:], "2>&1"):
			end()
			i += 3
		case strings.HasPrefix(s[i:], "<<"):
			end()
			cur.hasHeredoc = true
			i++
			for i+1 < len(s) && s[i+1] != ' ' {
				i++
			}
		case c == '>':
			end()
			redirect = ">"
			if i+1 < len(s) && s[i+1] == '>' {
				i++
			}
		case c == '<':
			end()
			redirect = "<"
		default:
			w.WriteByte(c)
			inWord = true
		}
	}
	next()
	return out
}

// heredocEnd is the word that ends a line's here-document, if it starts one.
var heredocEnd = regexp.MustCompile(`<<-?\s*'?([A-Za-z_]+)'?`)

// blockCmds splits a block into its simple commands, lines continued with \ joined, each here-document's text given
// to the command that reads it. The line each command starts on is kept, for messages.
func blockCmds(text string) []struct {
	cmd  shellCmd
	line int
} {
	var out []struct {
		cmd  shellCmd
		line int
	}
	lines := strings.Split(text, "\n")
	for i := 0; i < len(lines); i++ {
		start := i
		l := lines[i]
		for strings.HasSuffix(l, "\\") && i+1 < len(lines) {
			i++
			l = strings.TrimSuffix(l, "\\") + " " + strings.TrimSpace(lines[i])
		}
		cmds := shellLine(l)
		if m := heredocEnd.FindStringSubmatch(l); m != nil {
			var doc []string
			for i++; i < len(lines) && lines[i] != m[1]; i++ {
				doc = append(doc, lines[i])
			}
			for k := range cmds {
				if cmds[k].hasHeredoc {
					cmds[k].heredoc = strings.Join(doc, "\n") + "\n"
				}
			}
		}
		for _, c := range cmds {
			out = append(out, struct {
				cmd  shellCmd
				line int
			}{c, start})
		}
	}
	return out
}

// oasWords are a command's words from oas on, when it runs oas: sudo, sudo -u <user> and variables set before it
// left out. A systemd unit's ExecStart line runs one too.
func oasWords(words []string) ([]string, bool) {
	for len(words) > 0 {
		switch {
		case words[0] == "sudo" || words[0] == "env":
			words = words[1:]
			if len(words) > 1 && words[0] == "-u" {
				words = words[2:]
			}
		case envAssign.MatchString(words[0]):
			words = words[1:]
		default:
			if words[0] == "oas" || strings.HasSuffix(words[0], "/oas") {
				return words[1:], true
			}
			return nil, false
		}
	}
	return nil, false
}

var execStart = regexp.MustCompile(`^ExecStart=(.+)$`)

// unitCmds are the oas commands a here-document's systemd unit starts.
func unitCmds(doc string) [][]string {
	var out [][]string
	for _, l := range strings.Split(doc, "\n") {
		if m := execStart.FindStringSubmatch(l); m != nil {
			for _, c := range shellLine(m[1]) {
				if w, ok := oasWords(c.words); ok {
					out = append(out, w)
				}
			}
		}
	}
	return out
}

// checkOAS holds one oas command line to the reference: a command it documents, flags that command takes with values
// of their types, its required flags, and as many arguments as it takes, each one of its choices. A partial command,
// as the guides' text names one in passing, is held only to its command and flags. It returns the command's name.
func checkOAS(ref docRef, args []string, partial bool) (string, error) {
	byName := map[string]docCommand{}
	for _, c := range ref.Commands {
		byName[c.Name] = c
	}
	if len(args) == 0 {
		return "", fmt.Errorf("oas with no command")
	}
	var c docCommand
	n := 1
	if two, ok := byName[strings.Join(args[:min(2, len(args))], " ")]; ok && len(args) > 1 {
		c, n = two, 2
	} else if one, ok := byName[args[0]]; ok {
		c = one
	} else {
		return "", fmt.Errorf("oas %s: no such command in the reference", args[0])
	}
	if c.Subcommands != nil && !partial {
		return c.Name, fmt.Errorf("oas %s needs one of its subcommands: %s", c.Name, strings.Join(c.Subcommands, ", "))
	}
	flags := map[string]docFlag{}
	for _, f := range c.Flags {
		flags[f.Name] = f
	}
	given := map[string]bool{}
	var pos []string
	rest := args[n:]
	for k := 0; k < len(rest); k++ {
		a := rest[k]
		if len(a) < 2 || a[0] != '-' {
			pos = append(pos, a)
			continue
		}
		name, val, hasVal := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(a, "-"), "-"), "=")
		f, ok := flags[name]
		if !ok {
			return c.Name, fmt.Errorf("oas %s takes no --%s", c.Name, name)
		}
		given[name] = true
		if f.Type == "bool" {
			if hasVal {
				if _, err := strconv.ParseBool(val); err != nil {
					return c.Name, fmt.Errorf("oas %s --%s is a switch: %q isn't true or false", c.Name, name, val)
				}
			}
			continue
		}
		if !hasVal {
			if k+1 == len(rest) {
				return c.Name, fmt.Errorf("oas %s --%s needs a %s", c.Name, name, f.Type)
			}
			k++
			val = rest[k]
		}
		if err := checkValue(f.Type, val); err != nil {
			return c.Name, fmt.Errorf("oas %s --%s %s: %v", c.Name, name, val, err)
		}
	}
	if partial {
		return c.Name, nil
	}
	for _, f := range c.Flags {
		if f.Required && !given[f.Name] {
			return c.Name, fmt.Errorf("oas %s requires --%s", c.Name, f.Name)
		}
	}
	least, most := 0, len(c.Args)
	for _, a := range c.Args {
		if !a.Optional {
			least++
		}
		if a.Repeat {
			most = 1 << 30
		}
	}
	if len(pos) < least || len(pos) > most {
		return c.Name, fmt.Errorf("oas %s takes %d to %d arguments, and is given %d: %q", c.Name, least, min(most, 99),
			len(pos), pos)
	}
	for k, v := range pos {
		if a := c.Args[min(k, len(c.Args)-1)]; a.Choices != nil && !slices.Contains(a.Choices, v) {
			return c.Name, fmt.Errorf("oas %s: %q isn't one of %s's choices, %s", c.Name, v, a.Name,
				strings.Join(a.Choices, ", "))
		}
	}
	return c.Name, nil
}

// checkValue holds a flag's value to its type, as the flag package parses it; a value the shell fills in is taken.
func checkValue(kind, v string) error {
	if strings.Contains(v, "$") {
		return nil
	}
	var err error
	switch kind {
	case "int":
		_, err = strconv.ParseInt(v, 0, 64)
	case "uint":
		_, err = strconv.ParseUint(v, 0, 64)
	case "duration":
		_, err = time.ParseDuration(v)
	}
	if err != nil {
		return fmt.Errorf("isn't a %s", kind)
	}
	return nil
}

// textOf is every bit of a guide's prose, where it names commands in passing and links to pages.
func textOf(g guide) []string {
	out := append(slices.Clone(g.Intro), g.Summary)
	out = append(out, g.Needs...)
	for _, s := range g.Steps {
		for _, p := range s.Body {
			out = append(out, p.P, p.Note)
			out = append(out, p.List...)
		}
		for _, f := range s.Fixes {
			out = append(out, f.When, f.Do)
		}
	}
	return out
}

// checkGuide holds one guide to the reference and the site, and fills in what it runs.
func checkGuide(t *testing.T, ref docRef, g *guide, slugs map[string]*guide) {
	t.Helper()
	slugOf := map[string]string{}
	for _, c := range ref.Commands {
		slugOf[c.Name] = c.Slug
	}
	ids := map[string]bool{}
	used := map[string]bool{}
	use := func(s *guideStep, name string) {
		if !slices.Contains(s.Commands, name) {
			s.Commands = append(s.Commands, name)
		}
		if !used[name] {
			used[name] = true
			g.Commands = append(g.Commands, name)
		}
	}
	for si := range g.Steps {
		s := &g.Steps[si]
		if ids[s.ID] {
			t.Errorf("%s: two steps are #%s", g.Slug, s.ID)
		}
		ids[s.ID] = true
		for _, p := range s.Body {
			if p.Code == nil {
				continue
			}
			c := p.Code
			if strings.Contains(c.Text, "…") || placeholder.MatchString(c.Text) {
				t.Errorf("%s.md:%d: a command holds a placeholder; give an example value a reader replaces", g.Slug, c.line)
			}
			if c.Lang == "ps" {
				continue
			}
			runs := false
			for _, lc := range blockCmds(c.Text) {
				lines := [][]string{}
				if w, ok := oasWords(lc.cmd.words); ok {
					lines = append(lines, w)
				}
				lines = append(lines, unitCmds(lc.cmd.heredoc)...)
				for _, w := range lines {
					runs = true
					g.Checked.Commands++
					name, err := checkOAS(ref, w, false)
					if err != nil {
						t.Errorf("%s.md:%d: %v", g.Slug, c.line+lc.line+1, err)
					}
					if name != "" {
						use(s, name)
					}
				}
				if len(lc.cmd.words) > 1 && lc.cmd.words[0] == "curl" && exampleURL.MatchString(lc.cmd.words[len(lc.cmd.words)-1]) {
					runs = true
				}
			}
			if o := c.Output; o != nil {
				if o.Checked {
					g.Checked.Outputs++
				} else if runs {
					t.Errorf("%s.md:%d: a block that runs oas or reads a service shows what it prints, checked: "+
						"```output, not a sample", g.Slug, o.line)
				}
			}
		}
	}
	flags := map[string]bool{}
	for _, c := range ref.Commands {
		for _, f := range c.Flags {
			flags[f.Name] = true
		}
	}
	for _, text := range textOf(*g) {
		for _, m := range inlineRe.FindAllStringSubmatch(text, -1) {
			if f := flagNamed.FindStringSubmatch(m[1]); f != nil && !flags[f[1]] {
				t.Errorf("%s: `%s` names a flag no oas command takes", g.Slug, m[1])
			}
			if w, ok := oasWords(strings.Fields(m[1])); ok && len(w) > 0 {
				if _, err := checkOAS(ref, shellWords(strings.Join(w, " ")), true); err != nil {
					t.Errorf("%s: `%s`: %v", g.Slug, m[1], err)
				}
			}
		}
		for _, m := range linkRe.FindAllStringSubmatch(text, -1) {
			checkGuideLink(t, g, m[2], slugOf, slugs)
		}
	}
	for _, n := range g.Next {
		if _, ok := slugs[n]; !ok || n == g.Slug {
			t.Errorf("%s: next names %q, which isn't another guide", g.Slug, n)
		}
	}
	checkVars(t, *g)
}

// varWord is a character a var's example can't sit beside: the site rewrites an example only where it stands as a
// word of its own, so a name inside a longer one, as otters in sea-otters, stays.
func varWord(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-'
}

// varSafe is what the site lets a reader type for a name or a printed value: an unquoted shell word.
var varSafe = regexp.MustCompile(`^[A-Za-z0-9._:@/+-]+$`)

// checkVars holds a guide's examples to how the site rewrites them: each where a reader's value can stand, as a word
// of its own; a name or a printed value a shell word the site accepts; words only inside a here-document, where the
// shell reads nothing; and a printed value in a command, since that is where a reader must replace it.
func checkVars(t *testing.T, g guide) {
	t.Helper()
	for _, v := range g.Vars {
		if v.Kind == "text" && strings.ContainsAny(v.Value, `"\`) {
			t.Errorf("%s: var %q holds what a JSON string would have to escape", g.Slug, v.Value)
		}
		if v.Kind != "text" && !varSafe.MatchString(v.Value) {
			t.Errorf("%s: var %q isn't a value the site lets a reader type; quote words", g.Slug, v.Value)
		}
		inCode, inCmd := false, false
		var texts []string
		for _, s := range g.Steps {
			for _, p := range s.Body {
				for _, m := range inlineRe.FindAllStringSubmatch(p.P+" "+p.Note+" "+strings.Join(p.List, " "), -1) {
					texts = append(texts, m[1])
				}
				if p.Code == nil {
					continue
				}
				texts = append(texts, p.Code.Text)
				if p.Code.Output != nil {
					texts = append(texts, p.Code.Output.Text)
					inCode = inCode || strings.Contains(p.Code.Output.Text, v.Value)
				}
				inCode = inCode || strings.Contains(p.Code.Text, v.Value)
				until := ""
				for _, l := range strings.Split(p.Code.Text, "\n") {
					inCmd = inCmd || strings.Contains(l, v.Value)
					if until != "" {
						if l == until {
							until = ""
						}
						continue
					}
					if strings.Contains(l, v.Value) {
						if v.Kind == "text" {
							t.Errorf("%s.md:%d: var %q, words, is outside a here-document, where a shell would read it",
								g.Slug, p.Code.line, v.Value)
						}
					}
					if m := heredocEnd.FindStringSubmatch(l); m != nil {
						until = m[1]
					}
				}
			}
			for _, f := range s.Fixes {
				for _, m := range inlineRe.FindAllStringSubmatch(f.When+" "+f.Do, -1) {
					texts = append(texts, m[1])
				}
			}
		}
		if !inCode {
			t.Errorf("%s: var %q appears in none of its commands and outputs", g.Slug, v.Value)
		}
		if v.Kind == "printed" && !inCmd {
			t.Errorf("%s: printed value %q is in no command, where a reader would have to replace it", g.Slug, v.Value)
		}
		for _, text := range texts {
			for i := 0; ; {
				k := strings.Index(text[i:], v.Value)
				if k < 0 {
					break
				}
				at, end := i+k, i+k+len(v.Value)
				if at > 0 && varWord(text[at-1]) || end < len(text) && varWord(text[end]) {
					t.Errorf("%s: var %q sits inside a longer word in %q, so the site wouldn't rewrite it there",
						g.Slug, v.Value, text[max(0, at-12):min(len(text), end+12)])
				}
				i = end
			}
		}
	}
}

// checkGuideLink holds a link to the site: a command's reference page, a guide and its steps, or one of web/app's pages.
func checkGuideLink(t *testing.T, g *guide, href string, slugOf map[string]string, slugs map[string]*guide) {
	t.Helper()
	if strings.HasPrefix(href, "https://") {
		return
	}
	path, anchor, _ := strings.Cut(href, "#")
	target := g
	switch {
	case path == "":
	case strings.HasPrefix(path, "/docs/guides/"):
		target = slugs[strings.TrimPrefix(path, "/docs/guides/")]
	case strings.HasPrefix(path, "/docs/") && path != "/docs/guides":
		target = nil
		for _, s := range slugOf {
			if "/docs/"+s == path {
				return
			}
		}
		t.Errorf("%s links to %s, which is no command's page", g.Slug, href)
		return
	default:
		target = nil
		page := filepath.Join("..", "..", "web", "app", filepath.FromSlash(strings.TrimPrefix(path, "/")), "page.tsx")
		if _, err := os.Stat(page); err != nil || !strings.HasPrefix(path, "/") {
			t.Errorf("%s links to %s, which isn't one of the site's pages", g.Slug, href)
		}
	}
	if path != "" && target == nil && strings.HasPrefix(path, "/docs/guides/") {
		t.Errorf("%s links to %s, which isn't a guide", g.Slug, href)
		return
	}
	if anchor != "" && target != nil && !slices.ContainsFunc(target.Steps, func(s guideStep) bool { return s.ID == anchor }) {
		t.Errorf("%s links to %s, and that guide has no step #%s", g.Slug, href, anchor)
	}
}

// doctorChecks are the checks oas doctor makes, each with the statuses other than ok it can give, read from doctor.go:
// a status that isn't a literal can be either.
func doctorChecks(t *testing.T) map[string][]string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "doctor.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]string{}
	add := func(e ast.Expr) {
		cl, ok := e.(*ast.CompositeLit)
		if !ok || len(cl.Elts) < 2 {
			return
		}
		name, ok := lit(cl.Elts[0])
		if !ok {
			return
		}
		statuses := []string{"warn", "fail"}
		if s, ok := lit(cl.Elts[1]); ok {
			statuses = []string{s}
		}
		for _, s := range statuses {
			if s != "ok" && !slices.Contains(out[name], s) {
				out[name] = append(out[name], s)
			}
		}
		if _, ok := out[name]; !ok {
			out[name] = []string{}
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		cl, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}
		switch ty := cl.Type.(type) {
		case *ast.Ident:
			if ty.Name == "check" {
				add(cl)
			}
		case *ast.ArrayType:
			if id, ok := ty.Elt.(*ast.Ident); ok && id.Name == "check" {
				for _, e := range cl.Elts {
					add(e)
				}
			}
		}
		return true
	})
	return out
}

// leftLit is the first string literal an expression builds its text from: a format's, or a sum's left end.
func leftLit(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.BasicLit:
		s, _ := lit(e)
		return s
	case *ast.BinaryExpr:
		return leftLit(e.X)
	case *ast.CallExpr:
		if len(e.Args) > 0 {
			return leftLit(e.Args[0])
		}
	}
	return ""
}

var alarmKind = regexp.MustCompile(`^[A-Z]{2,}(?: [A-Z]{2,})*\b`)

// alarmKinds are the alarms a bridge raises, as the doctor guide must name them: the words doctor's alarmSeverity
// sorts them by, the capital kind an alarm's text starts with, and, for one with neither, its text up to its first
// value or colon.
func alarmKinds(t *testing.T) []string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "doctor.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var severity []string
	ast.Inspect(f, func(n ast.Node) bool {
		if fn, ok := n.(*ast.FuncDecl); ok && fn.Name.Name == "alarmSeverity" {
			ast.Inspect(fn, func(n ast.Node) bool {
				if cl, ok := n.(*ast.CompositeLit); ok && severity == nil {
					for _, e := range cl.Elts {
						if s, ok := lit(e); ok {
							severity = append(severity, s)
						}
					}
				}
				return true
			})
		}
		return true
	})
	if len(severity) < 5 {
		t.Fatalf("read only %q from alarmSeverity", severity)
	}
	out := slices.Clone(severity)
	files, _ := filepath.Glob(filepath.Join("..", "..", "internal", "bridge", "*.go"))
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			arg := -1
			switch {
			case ok && sel.Sel.Name == "alarm" && len(call.Args) == 1:
				arg = 0
			case ok && sel.Sel.Name == "alarmFor" && len(call.Args) == 2:
				arg = 1
			}
			if arg < 0 {
				return true
			}
			text := leftLit(call.Args[arg])
			kind := alarmKind.FindString(text)
			if kind == "" && !slices.ContainsFunc(severity, func(w string) bool { return strings.Contains(text, w) }) {
				kind = strings.TrimSpace(text[:strings.IndexAny(text+"%", "%:")])
			}
			if kind != "" && !slices.Contains(out, kind) {
				out = append(out, kind)
			}
			return true
		})
	}
	if len(out) < len(severity)+5 {
		t.Fatalf("read only %q from the bridge's alarms", out)
	}
	return out
}

// checkDoctorGuide holds the doctor guide to oas doctor: a step #check-<name> for every check it makes, which says
// what each status other than ok it can give means, and #check-alarms names every alarm a bridge raises.
func checkDoctorGuide(t *testing.T, g guide) {
	t.Helper()
	checks := doctorChecks(t)
	if len(checks) < 10 {
		t.Fatalf("read only %d checks from doctor.go: %v", len(checks), checks)
	}
	for name, statuses := range checks {
		i := slices.IndexFunc(g.Steps, func(s guideStep) bool { return s.ID == "check-"+name })
		if i < 0 {
			t.Errorf("oas doctor checks %s, and the %s guide has no step #check-%s", name, g.Slug, name)
			continue
		}
		var text strings.Builder
		for _, p := range g.Steps[i].Body {
			text.WriteString(p.P + p.Note + strings.Join(p.List, " "))
			if p.Code != nil && p.Code.Output != nil {
				text.WriteString(p.Code.Output.Text)
			}
		}
		for _, s := range statuses {
			if !strings.Contains(text.String(), strings.ToUpper(s)) {
				t.Errorf("oas doctor's %s check can %s, and #check-%s doesn't say when (%s)", name, s, name, strings.ToUpper(s))
			}
		}
	}
	for _, s := range g.Steps {
		if name, ok := strings.CutPrefix(s.ID, "check-"); ok {
			if _, real := checks[name]; !real {
				t.Errorf("#%s explains a check oas doctor doesn't make", s.ID)
			}
		}
	}
	i := slices.IndexFunc(g.Steps, func(s guideStep) bool { return s.ID == "check-alarms" })
	var text strings.Builder
	for _, p := range g.Steps[max(i, 0)].Body {
		text.WriteString(p.P + " " + p.Note + " " + strings.Join(p.List, " ") + " ")
	}
	for _, k := range alarmKinds(t) {
		if !strings.Contains(text.String(), k) {
			t.Errorf("a bridge raises %q alarms, and #check-alarms doesn't say what they mean", k)
		}
	}
}

func encodeGuides(d guideDoc) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	enc.Encode(d)
	return b.Bytes()
}

// TestGuides holds the guides to the CLI: every oas command they run, in a block or a systemd unit, is one the reference
// documents, with flags it takes, values of their types, its required flags and its arguments; every command their
// text names exists with the flags it gives, and every flag it names alone is one some command takes; every link is a
// page; the doctor guide explains every check oas doctor
// makes; and the site's copy, web/lib/docs/guides.json, is the guides as they are.
func TestGuides(t *testing.T) {
	ref := readReference(t)
	guides := readGuides(t)
	slugs := map[string]*guide{}
	for i := range guides {
		g := &guides[i]
		if !slugRe.MatchString(g.Slug) {
			t.Errorf("%q isn't a guide's address: lowercase words and dashes", g.Slug)
		}
		slugs[g.Slug] = g
	}
	for _, c := range ref.Commands {
		if c.Slug == "guides" {
			t.Errorf("oas %s would take the guides' address, /docs/guides", c.Name)
		}
	}
	for i := range guides {
		checkGuide(t, ref, &guides[i], slugs)
	}
	doctorGuide, ok := slugs["troubleshoot-with-doctor"]
	if !ok {
		t.Fatal("no troubleshoot-with-doctor guide")
	}
	checkDoctorGuide(t, *doctorGuide)
	if t.Failed() {
		return
	}
	doc := encodeGuides(guideDoc{Generator: "go test ./cmd/oas -run 'TestGuides$' -update", Guides: guides})
	if *update {
		if err := os.WriteFile(guidesCopy, doc, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	have, err := os.ReadFile(guidesCopy)
	if err != nil || !bytes.Equal(have, doc) {
		t.Fatalf("%s isn't the guides as they are (%v); run go test ./cmd/oas -run 'TestGuides$' -update", guidesCopy,
			err)
	}
}

// TestGuideCommandChecks holds the checker itself to what it must refuse, so a guide can't pass by a check gone soft.
func TestGuideCommandChecks(t *testing.T) {
	ref := readReference(t)
	for _, c := range []struct {
		line string
		ok   bool
	}{
		{"oas host --dir /var/lib/oas/host --url https://swarms.example.org --listen 127.0.0.1:8080", true},
		{"oas host --dir /var/lib/oas/host", false},                               // its required --url
		{"oas host --url https://swarms.example.org --port 8080", false},          // no such flag
		{"oas host --url https://swarms.example.org --tick 30", false},            // a duration
		{"oas host --url https://swarms.example.org --rate fast", false},          // an int
		{"oas host --url https://swarms.example.org --allow-create=maybe", false}, // a switch
		{"oas create --host https://swarms.example.org --name otters --goal 'Collect facts' --lease-rounds -5", false},
		{"oas hosts --url https://swarms.example.org", false}, // no such command
		{"oas standby --dir /var/lib/oas/standby", false},     // a group, not a command
		{"oas vote p-1a2b3c4d5e maybe", false},                // not a choice
		{"oas vote p-1a2b3c4d5e yes --reason 'Good'", true},   // flags after arguments
		{"oas standby add --dir /var/lib/oas/standby https://swarms.example.org/s/otters", true},
		{"oas standby add --dir /var/lib/oas/standby", false}, // its argument
		{"oas propose host.move standby.example.net", false},  // its required --rationale
		{"oas join 'https://swarms.example.org/s/otters#oas1x' --harness codex --autonomy work", true},
	} {
		w, _ := oasWords(shellWords(c.line))
		_, err := checkOAS(ref, w, false)
		if (err == nil) != c.ok {
			t.Errorf("%s: %v, want ok=%v", c.line, err, c.ok)
		}
	}
	var got [][]string
	for _, lc := range blockCmds("sudo tee /etc/x.service > /dev/null <<'EOF'\n[Service]\nExecStart=/usr/local/bin/oas witness --dir /w --listen :1\nEOF\nsudo systemctl daemon-reload && \\\n  sudo -u oas oas version") {
		if w, ok := oasWords(lc.cmd.words); ok {
			got = append(got, w)
		}
		got = append(got, unitCmds(lc.cmd.heredoc)...)
	}
	if want := [][]string{{"witness", "--dir", "/w", "--listen", ":1"}, {"version"}}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("read %q from a block, want %q", got, want)
	}
}
