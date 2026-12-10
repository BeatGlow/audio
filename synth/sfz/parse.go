package sfz

import (
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"

	"github.com/BeatGlow/audio/synth"
)

// loader holds what the files of one load share.
type loader struct {
	fsys fs.FS
	opts LoadOptions
	info Info
	wt   *synth.Wavetable

	samples map[string]sampleEntry
	frames  int

	includes int
	bytes    int
}

func newLoader(fsys fs.FS, opts LoadOptions) *loader {
	if opts.MaxRegions <= 0 {
		opts.MaxRegions = defaultMaxRegions
	}
	if opts.MaxSampleFrames <= 0 {
		opts.MaxSampleFrames = defaultMaxFrames
	}
	if opts.MaxIncludeDepth <= 0 {
		opts.MaxIncludeDepth = defaultMaxDepth
	}
	// SostenutoHoldsSustained: [C] matches the sforzando render; sforzando
	// 1.982 and sfizz hold a note sustained when sostenuto goes down.
	wt := &synth.Wavetable{Gain: mixGain, SostenutoHoldsSustained: true}
	return &loader{fsys: fsys, opts: opts, wt: wt, samples: map[string]sampleEntry{}}
}

// mixGain is the gain of the mix of an SFZ bank: unity, so that a region
// plays at the absolute level of sforzando (C: the format sets no level, so
// it matches the sforzando render; sforzando 1.982 measured 0.0 dB from a
// unity mix on single, panned, stereo, layered and
// three-voice fixtures at velocity 127 and 64, CC7 default, 100 and
// 127).
const mixGain = 1

func errf(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrFormat}, args...)...)
}

// loadFile parses one SFZ file into a preset.
func (l *loader) loadFile(name string, bank uint16, program uint8, label string) error {
	if label == "" {
		label = presetName(name)
	}
	p := &parser{
		l:       l,
		rootDir: path.Dir(name),
		vars:    map[string]string{},
		preset:  synth.Preset{Name: label, Bank: bank, Program: program},
	}
	if err := p.file(name, 0); err != nil {
		return err
	}
	if err := p.flush(); err != nil {
		return err
	}
	p.assignClasses()
	if len(p.preset.Regions) == 0 {
		return errf("%s makes no playable regions", name)
	}
	l.wt.Presets = append(l.wt.Presets, p.preset)
	return nil
}

type section uint8

const (
	secNone section = iota
	secControl
	secGlobal
	secMaster
	secGroup
	secRegion
	secCurve
	secIgnored
)

// parser reads the files of one preset.
type parser struct {
	l       *loader
	rootDir string
	vars    map[string]string
	maxName int // the longest variable name, without the $.
	preset  synth.Preset

	sec         section
	defaultPath string
	// ops are the opcodes of the global, master, group and region levels,
	// in that order.
	ops [4]map[string]string

	// curves are the <curve> headers read so far, by curve_index, and
	// curveOps the opcodes of the one being read.
	curves   map[int]*curve
	curveOps map[string]string

	// refs holds the group and off_by of each region for assignClasses.
	refs []groupRef
}

// file parses name at include depth depth.
func (p *parser) file(name string, depth int) error {
	l := p.l
	if !fs.ValidPath(name) {
		return errf("file name %q leaves the file system", name)
	}
	if found, err := l.resolve(name); err == nil {
		name = found
	}
	f, err := l.fsys.Open(name)
	if err != nil {
		if depth > 0 {
			return errf("include: %v", err)
		}
		return err
	}
	data, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	_ = f.Close()
	if err != nil {
		return err
	}
	if len(data) > maxFileBytes {
		return errf("%s is larger than %d bytes", name, maxFileBytes)
	}
	if l.bytes += len(data); l.bytes > maxTotalBytes {
		return errf("SFZ files are larger than %d bytes together", maxTotalBytes)
	}
	l.info.Files++

	text := strings.TrimPrefix(stripComments(string(data)), "\xef\xbb\xbf")
	dir := path.Dir(name)
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		switch {
		case line == "":
		case strings.HasPrefix(line, "#define"):
			if err := p.define(line[len("#define"):]); err != nil {
				return err
			}
		case strings.HasPrefix(line, "#include"):
			if err := p.include(line[len("#include"):], dir, depth); err != nil {
				return err
			}
		case line[0] == '#':
			// An unknown directive.
		default:
			line, err := p.expand(line)
			if err != nil {
				return err
			}
			if err := p.tokens(line); err != nil {
				return err
			}
		}
	}
	return nil
}

// stripComments removes // and /* */ comments, keeping the line breaks.
func stripComments(s string) string {
	if !strings.Contains(s, "/") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		switch {
		case s[i] == '/' && i+1 < len(s) && s[i+1] == '/':
			for i < len(s) && s[i] != '\n' && s[i] != '\r' {
				i++
			}
		case s[i] == '/' && i+1 < len(s) && s[i+1] == '*':
			i += 2
			for i < len(s) && (s[i] != '*' || i+1 >= len(s) || s[i+1] != '/') {
				if s[i] == '\n' || s[i] == '\r' {
					b.WriteByte(s[i])
				}
				i++
			}
			i = min(i+2, len(s))
		default:
			b.WriteByte(s[i])
			i++
		}
	}
	return b.String()
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\f' || c == '\v' }

func isIdent(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// define handles the text after #define: $NAME and a value to the line end.
func (p *parser) define(rest string) error {
	rest = strings.TrimSpace(rest)
	name, value, _ := strings.Cut(rest, " ")
	if i := strings.IndexByte(name, '\t'); i >= 0 {
		name, value = name[:i], name[i+1:]+" "+value
	}
	if len(name) < 2 || name[0] != '$' {
		return nil
	}
	value, err := p.expand(strings.TrimSpace(value))
	if err != nil {
		return err
	}
	if _, ok := p.vars[name[1:]]; !ok && len(p.vars) >= maxVariables {
		return errf("more than %d #define variables", maxVariables)
	}
	p.vars[name[1:]] = value
	p.maxName = max(p.maxName, len(name)-1)
	return nil
}

// expand replaces $NAME variables. A name that is not defined stays as is.
func (p *parser) expand(s string) (string, error) {
	if len(p.vars) == 0 || !strings.Contains(s, "$") {
		return s, nil
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] != '$' {
			b.WriteByte(s[i])
			i++
			continue
		}
		j := i + 1
		for j < len(s) && isIdent(s[j]) {
			j++
		}
		// Use the longest defined name; no longer one can match.
		k := min(j, i+1+p.maxName)
		for ; k > i+1; k-- {
			if _, ok := p.vars[s[i+1:k]]; ok {
				break
			}
		}
		if k == i+1 {
			b.WriteByte('$')
			i++
			continue
		}
		b.WriteString(p.vars[s[i+1:k]])
		i = k
		if b.Len() > maxExpanded {
			return "", errf("a line grows beyond %d bytes with variables", maxExpanded)
		}
	}
	// Growth counts against the input budget, so that many short lines
	// with large variables cannot do unbounded work. Shrinking credits
	// nothing back.
	if p.l.bytes += max(0, b.Len()-len(s)); p.l.bytes > maxTotalBytes {
		return "", errf("variable replacement exceeds %d bytes in total", maxTotalBytes)
	}
	return b.String(), nil
}

// include handles the text after #include.
func (p *parser) include(rest, dir string, depth int) error {
	rest, err := p.expand(strings.TrimSpace(rest))
	if err != nil {
		return err
	}
	if i := strings.IndexByte(rest, '"'); i >= 0 {
		rest = rest[i+1:]
		if j := strings.LastIndexByte(rest, '"'); j >= 0 {
			rest = rest[:j]
		}
	}
	rest = strings.ReplaceAll(strings.TrimSpace(rest), `\`, "/")
	if rest == "" {
		return nil
	}
	if depth+1 > p.l.opts.MaxIncludeDepth {
		return errf("includes are nested deeper than %d", p.l.opts.MaxIncludeDepth)
	}
	if p.l.includes++; p.l.includes > maxIncludes {
		return errf("more than %d includes", maxIncludes)
	}
	return p.file(joinPath(dir, rest), depth+1)
}

// joinPath joins dir and name and cleans the result. The result may not be
// a valid fs path when name climbs out of dir; file and the sample lookup
// check that.
func joinPath(dir, name string) string {
	return path.Clean(path.Join(dir, name))
}

// tokens reads the headers and opcodes of one line.
func (p *parser) tokens(line string) error {
	n := len(line)
	for i := 0; i < n; {
		if isSpace(line[i]) {
			i++
			continue
		}
		if line[i] == '<' {
			j := strings.IndexByte(line[i:], '>')
			if j < 0 {
				return errf("unterminated header %q", clip(line[i:]))
			}
			if err := p.header(strings.ToLower(strings.TrimSpace(line[i+1 : i+j]))); err != nil {
				return err
			}
			i += j + 1
			continue
		}
		j := i
		for j < n && line[j] != '=' && line[j] != '<' && !isSpace(line[j]) {
			j++
		}
		if j >= n || line[j] != '=' {
			// A stray word.
			i = max(j, i+1)
			continue
		}
		end := valueEnd(line, j+1)
		p.opcode(strings.ToLower(line[i:j]), strings.TrimSpace(line[j+1:end]))
		i = end
	}
	return nil
}

func clip(s string) string {
	if len(s) > 32 {
		return s[:32] + "..."
	}
	return s
}

// valueEnd is where the value that starts at s ends: before the whitespace
// that precedes the next header or name=, else at the end of the line.
func valueEnd(line string, s int) int {
	n := len(line)
	for k := s; k < n; {
		if !isSpace(line[k]) {
			k++
			continue
		}
		m := k
		for m < n && isSpace(line[m]) {
			m++
		}
		if m < n && (line[m] == '<' || opcodeAt(line, m)) {
			return k
		}
		k = m
	}
	return n
}

// opcodeAt reports whether name= starts at i.
func opcodeAt(line string, i int) bool {
	c := line[i]
	if c != '_' && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') {
		return false
	}
	for i < len(line) && isIdent(line[i]) {
		i++
	}
	return i < len(line) && line[i] == '='
}

// header starts a section.
func (p *parser) header(name string) error {
	if err := p.flush(); err != nil {
		return err
	}
	switch name {
	case "control":
		p.sec = secControl
	case "global":
		p.sec = secGlobal
		p.ops = [4]map[string]string{}
	case "master":
		p.sec = secMaster
		p.ops[1], p.ops[2], p.ops[3] = nil, nil, nil
	case "group":
		p.sec = secGroup
		p.ops[2], p.ops[3] = nil, nil
	case "region":
		p.sec = secRegion
		p.ops[3] = nil
	case "curve":
		p.sec = secCurve
		p.curveOps = map[string]string{}
	default:
		p.sec = secIgnored
		bump(&p.l.info.Unsupported, "<"+name+">")
	}
	return nil
}

// opcode stores one opcode in the current section.
func (p *parser) opcode(name, value string) {
	name = canonical(name)
	switch p.sec {
	case secControl:
		switch {
		case name == "default_path":
			p.defaultPath = strings.ReplaceAll(value, `\`, "/")
		case strings.HasPrefix(name, "set_cc") || strings.HasPrefix(name, "set_hdcc"):
			p.setCC(name, value)
		case silent(name):
		default:
			bump(&p.l.info.Unsupported, name)
		}
	case secCurve:
		if len(p.curveOps) < 2*tableLen+2 {
			p.curveOps[name] = value
		}
	case secGlobal, secMaster, secGroup, secRegion:
		level := int(p.sec - secGlobal)
		m := p.ops[level]
		if m == nil {
			m = map[string]string{}
			p.ops[level] = m
		}
		if _, ok := m[name]; !ok && len(m) >= maxScopeOps {
			bump(&p.l.info.Unsupported, "(opcode limit)")
			return
		}
		m[name] = value
	}
}

// canonical maps older and alternate opcode names to the ones used here.
func canonical(name string) string {
	switch name {
	case "loopmode":
		return "loop_mode"
	case "loopstart":
		return "loop_start"
	case "loopend":
		return "loop_end"
	case "offby":
		return "off_by"
	case "polyphony_group":
		return "group"
	case "fil1_type":
		return "fil_type"
	case "filtype":
		return "fil_type"
	case "pitch": // the fine tuning in cents, an alias of tune.
		return "tune"
	}
	return name
}

// silent reports opcodes that carry no sound: labels and hints.
func silent(name string) bool {
	switch name {
	case "default_path", "comment", "sample_quality", "oscillator_quality", "sw_label":
		return true
	}
	return strings.HasSuffix(name, "_label") || strings.HasPrefix(name, "label_") || strings.HasPrefix(name, "hint_")
}
