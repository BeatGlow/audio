package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/codec/aac"
	"github.com/BeatGlow/audio/media/codec/dsd"
	"github.com/BeatGlow/audio/media/codec/mp3"
	"github.com/BeatGlow/audio/media/codec/opus"
	"github.com/BeatGlow/audio/media/codec/vorbis"
	"github.com/BeatGlow/audio/media/container/wave"
)

// pcmCodec stands for "the PCM codec that fits the source". It is resolved
// once the source format is known.
const pcmCodec media.CodecID = "pcm"

// outputFormat is a container and a codec chosen with --format or an output
// extension.
type outputFormat struct {
	container media.MuxContainer
	codec     media.CodecID // pcmCodec until the source format is known.
}

// codecOptions holds the codec settings given on the command line.
type codecOptions struct {
	bitrateKbps int
	quality     float64
	dsdRate     int

	bitrateSet, qualitySet, dsdRateSet bool
}

// defaultCodecs names the codec a container writes when --format gives none.
var defaultCodecs = map[string]media.CodecID{
	"wave":      pcmCodec,
	"aiff":      pcmCodec,
	"aifc":      pcmCodec,
	"aifc-twos": "pcm-s16be",
	"matroska":  pcmCodec,
	"flac":      "flac",
	"tta":       "tta",
	"mp3":       mp3.ID,
	"adts":      aac.ID,
	"mp4":       "alac",
	"caf":       "alac",
	"ogg":       vorbis.ID,
	"webm":      opus.ID,
	"dsf":       dsd.ID,
}

// shortNames map a common name to a container and codec. A name that
// matches a container is that container with its default codec.
var shortNames = map[string]string{
	"wav":    "wave",
	"aif":    "aiff",
	"caff":   "caf",
	"m4a":    "mp4/alac",
	"alac":   "mp4/alac",
	"aac":    "adts/aac",
	"mka":    "matroska",
	"mkv":    "matroska",
	"oga":    "ogg",
	"vorbis": "ogg/vorbis",
	"opus":   "ogg/opus",
	"dsd":    "dsf/dsd",
}

// extensionDefaults selects a format for a suffix that more than one
// container writes, or that needs a codec other than the container default.
var extensionDefaults = map[string]string{
	".aifc": "aifc",
	".caf":  "caf",
	".opus": "ogg/opus",
	".rf64": "rf64",
	".bw64": "bw64",
}

// muxContainers lists the containers that can write, by name.
func muxContainers() []media.MuxContainer {
	var found []media.MuxContainer
	for _, c := range media.Containers() {
		if mux, ok := c.(media.MuxContainer); ok {
			found = append(found, mux)
		}
	}
	slices.SortFunc(found, func(a, b media.MuxContainer) int { return strings.Compare(a.Name(), b.Name()) })
	return found
}

// encodeCodecs lists the codecs that can encode, by ID.
func encodeCodecs() []media.EncodeCodec {
	var found []media.EncodeCodec
	for _, c := range media.Codecs() {
		if enc, ok := c.(media.EncodeCodec); ok {
			found = append(found, enc)
		}
	}
	slices.SortFunc(found, func(a, b media.EncodeCodec) int { return strings.Compare(string(a.ID()), string(b.ID())) })
	return found
}

func lookupMux(name string) (media.MuxContainer, bool) {
	switch name {
	case "rf64":
		return waveSignature(wave.RF64)
	case "bw64":
		return waveSignature(wave.BW64)
	}
	for _, c := range muxContainers() {
		if c.Name() == name {
			return c, true
		}
	}
	return nil, false
}

// waveSignature is the wave container that always writes the signature,
// when the registry has wave. RF64 and BW64 are signatures of one container,
// so they are not registered under names of their own.
func waveSignature(sig wave.Signature) (media.MuxContainer, bool) {
	if _, ok := lookupMuxRegistered(wave.Name); !ok {
		return nil, false
	}
	return signedWave{Container: wave.Container{Signature: sig}, name: strings.ToLower(string(sig))}, true
}

func lookupMuxRegistered(name string) (media.MuxContainer, bool) {
	for _, c := range muxContainers() {
		if c.Name() == name {
			return c, true
		}
	}
	return nil, false
}

// signedWave is a wave container with a fixed signature under its own name.
type signedWave struct {
	wave.Container
	name string
}

func (s signedWave) Name() string { return s.name }

func (s signedWave) Extensions() []string { return []string{"." + s.name} }

func lookupEncoder(id media.CodecID) (media.EncodeCodec, bool) {
	for _, c := range encodeCodecs() {
		if c.ID() == id {
			return c, true
		}
	}
	return nil, false
}

// transcodeFormatHelp lists the output formats of the registry for the
// help text: each writing container with the codecs it accepts.
func transcodeFormatHelp() string {
	var lines []string
	for _, c := range muxContainers() {
		var ids []string
		for _, id := range acceptedCodecs(c) {
			ids = append(ids, string(id))
		}
		line := c.Name() + ": " + strings.Join(ids, ", ")
		if def, ok := defaultCodecs[c.Name()]; ok {
			line += " (default " + string(def) + ")"
		}
		lines = append(lines, line)
	}
	if _, ok := lookupMuxRegistered(wave.Name); ok {
		lines = append(lines, "rf64, bw64: the wave codecs with an RF64 or BW64 signature")
	}
	return strings.Join(lines, "\n   ")
}

// acceptedCodecs lists the encoders a container accepts.
func acceptedCodecs(c media.MuxContainer) []media.CodecID {
	var ids []media.CodecID
	for _, codec := range encodeCodecs() {
		if c.Accepts(codec.ID()) {
			ids = append(ids, codec.ID())
		}
	}
	return ids
}

func shortNameHelp() string {
	names := make([]string, 0, len(shortNames))
	for name, target := range shortNames {
		names = append(names, name+" ("+target+")")
	}
	slices.Sort(names)
	return strings.Join(names, ", ")
}

// selectOutputFormat resolves --format or, without it, the output extension.
func selectOutputFormat(name, output string, explicit bool) (outputFormat, error) {
	if explicit {
		return parseOutputFormat(name)
	}
	ext := strings.ToLower(filepath.Ext(output))
	if ext == "" {
		return outputFormat{}, errors.New("specify an output extension or use --format")
	}
	if spec, ok := extensionDefaults[ext]; ok {
		return parseOutputFormat(spec)
	}
	var names []string
	for _, c := range muxContainers() {
		if slices.Contains(c.Extensions(), ext) {
			names = append(names, c.Name())
		}
	}
	switch len(names) {
	case 0:
		return outputFormat{}, fmt.Errorf("cannot infer an output format from %q. Use --format", ext)
	case 1:
		return parseOutputFormat(names[0])
	default:
		return outputFormat{}, fmt.Errorf("choose one of %s with --format for %s", strings.Join(names, ", "), ext)
	}
}

// parseOutputFormat reads container[/codec], or a short name.
func parseOutputFormat(spec string) (outputFormat, error) {
	spec = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(spec), "."))
	name, codecName, hasCodec := strings.Cut(spec, "/")
	if _, ok := lookupMux(name); !ok {
		if target, ok := shortNames[name]; ok {
			var shortCodec string
			name, shortCodec, _ = strings.Cut(target, "/")
			if !hasCodec {
				codecName, hasCodec = shortCodec, shortCodec != ""
			}
		}
	}
	container, ok := lookupMux(name)
	if !ok {
		return outputFormat{}, fmt.Errorf("unsupported output format %q", spec)
	}
	format := outputFormat{container: container}
	if !hasCodec {
		format.codec = defaultCodecFor(container)
		if format.codec == "" {
			return outputFormat{}, fmt.Errorf("choose a codec for %s: --format %s/<codec>", container.Name(), container.Name())
		}
		return format, nil
	}
	format.codec = media.CodecID(codecName)
	if format.codec == pcmCodec {
		return format, nil
	}
	if _, ok := lookupEncoder(format.codec); !ok {
		return outputFormat{}, fmt.Errorf("unsupported output codec %q", codecName)
	}
	if !container.Accepts(format.codec) {
		return outputFormat{}, fmt.Errorf("%s cannot hold %s. It accepts %s",
			container.Name(), codecName, joinCodecIDs(acceptedCodecs(container)))
	}
	return format, nil
}

func joinCodecIDs(ids []media.CodecID) string {
	names := make([]string, len(ids))
	for i, id := range ids {
		names[i] = string(id)
	}
	return strings.Join(names, ", ")
}

// defaultCodecFor is the codec a container writes without --format codec.
func defaultCodecFor(c media.MuxContainer) media.CodecID {
	if id, ok := defaultCodecs[c.Name()]; ok {
		return id
	}
	if _, ok := c.(signedWave); ok {
		return pcmCodec
	}
	if ids := acceptedCodecs(c); len(ids) > 0 {
		return ids[0]
	}
	return ""
}

// sampleKind is the sample type to read for the codec: 32 or 64 for floats,
// -1 for unsigned integers and 0 for signed integers.
func sampleKind(id media.CodecID) int {
	switch id {
	case aac.ID, mp3.ID, opus.ID, vorbis.ID:
		return 32
	}
	if kind, bits, _, ok := parsePCMID(id); ok {
		switch kind {
		case audio.FloatPCM:
			return bits
		case audio.UnsignedPCM:
			return -1
		}
	}
	return 0
}

// parsePCMID reads the storage form from a name such as pcm-s24le.
func parsePCMID(id media.CodecID) (kind audio.Kind, bits int, bigEndian, ok bool) {
	rest, found := strings.CutPrefix(string(id), "pcm-")
	if !found || len(rest) < 2 {
		return 0, 0, false, false
	}
	switch rest[0] {
	case 'u':
		kind = audio.UnsignedPCM
	case 's':
		kind = audio.SignedPCM
	case 'f':
		kind = audio.FloatPCM
	default:
		return 0, 0, false, false
	}
	digits := strings.TrimRight(rest[1:], "lbe")
	bits, err := strconv.Atoi(digits)
	if err != nil {
		return 0, 0, false, false
	}
	return kind, bits, strings.HasSuffix(rest, "be"), true
}

// floatFallback is the depth a float source takes in a codec that holds no
// float samples: 24-bit integers (tag C: the user's choice of 2026-12-08).
var floatFallback = audio.Encoding{Kind: audio.SignedPCM, Bits: 24}

// depthHelp describes --depth and the defaults.
const depthHelp = "Sample depth of PCM and lossless output: a bit count such as 8, 16, 20, 24 or 32 for integer samples, " +
	"or f32 or f64 for float, as far as the codec holds it. " +
	"Defaults to the source depth. A float source, such as MIDI, gives float PCM where the container holds float and 24-bit samples in flac, alac, tta and other PCM; " +
	"an integer depth the codec lacks becomes the narrowest depth that holds it, or the widest. " +
	"A codec with a depth in its name, such as pcm-s24le, has that depth; alaw, mulaw and ima4 take 16 only; lossy codecs and dsd take no depth."

// parseDepth reads a --depth value: a bit count, or f32 or f64.
func parseDepth(s string) (audio.Encoding, error) {
	switch v := strings.ToLower(strings.TrimSpace(s)); v {
	case "f32", "f64":
		bits, _ := strconv.Atoi(v[1:])
		return audio.Encoding{Kind: audio.FloatPCM, Bits: bits}, nil
	default:
		bits, err := strconv.Atoi(v)
		if err != nil || bits < 1 || bits > 64 {
			return audio.Encoding{}, fmt.Errorf("--depth %q is not a bit count, f32 or f64", s)
		}
		return audio.Encoding{Kind: audio.SignedPCM, Bits: bits}, nil
	}
}

// describeDepth writes a depth as --depth takes it.
func describeDepth(e audio.Encoding) string {
	if e.Kind == audio.FloatPCM {
		return fmt.Sprintf("f%d", e.Bits)
	}
	return strconv.Itoa(e.Bits)
}

// resolveDepth picks the concrete codec and the PCM encoding it is fed for
// the target. With --depth (set), depth must be one the codec holds. Without
// it the source encoding src decides, through [nearestDepth]. A zero
// encoding Kind keeps the source encoding.
func resolveDepth(f outputFormat, depth audio.Encoding, set bool, src audio.Encoding) (media.CodecID, audio.Encoding, error) {
	pick := func(held []audio.Encoding) (audio.Encoding, error) {
		if !set {
			if e, ok := nearestDepth(src, held); ok {
				return e, nil
			}
			return audio.Encoding{}, fmt.Errorf("%s holds no PCM depth", f.codec)
		}
		if slices.Contains(held, depth) {
			return depth, nil
		}
		return audio.Encoding{}, fmt.Errorf("%s holds %s samples, not --depth %s", f.codec, describeDepths(held), describeDepth(depth))
	}
	integers := func(depths ...int) []audio.Encoding {
		held := make([]audio.Encoding, len(depths))
		for i, d := range depths {
			held[i] = audio.Encoding{Kind: audio.SignedPCM, Bits: d}
		}
		return held
	}
	switch id := f.codec; id {
	case aac.ID, mp3.ID, opus.ID, vorbis.ID, dsd.ID:
		if set {
			return "", audio.Encoding{}, fmt.Errorf("--depth applies to PCM and lossless codecs, not %s", id)
		}
		if id == dsd.ID {
			return id, audio.Encoding{}, nil
		}
		return id, audio.Encoding{Kind: audio.FloatPCM, Bits: 32}, nil
	case "alaw", "mulaw", "ima4":
		// G.711 and IMA ADPCM code 16-bit PCM, whatever the source.
		if !set {
			return id, audio.Encoding{Kind: audio.SignedPCM, Bits: 16}, nil
		}
		e, err := pick(integers(16))
		return id, e, err
	case "flac":
		// RFC 9639 allows 4 to 32 bits; the encoder writes 8 to 32.
		var depths []int
		for d := 8; d <= 32; d++ {
			depths = append(depths, d)
		}
		e, err := pick(integers(depths...))
		return id, e, err
	case "alac":
		e, err := pick(integers(16, 20, 24, 32))
		return id, e, err
	case "tta":
		e, err := pick(integers(8, 16, 24))
		return id, e, err
	case pcmCodec:
		held := containerDepths(f.container)
		if len(held) == 0 {
			return "", audio.Encoding{}, fmt.Errorf("%s holds no PCM codec", f.container.Name())
		}
		want := depth
		if !set {
			want, _ = nearestDepth(src, held)
		}
		return pcmChoice(f.container, want)
	}
	if kind, bits, _, ok := parsePCMID(f.codec); ok {
		have := audio.Encoding{Kind: kind, Bits: bits}
		if set && ((depth.Kind == audio.FloatPCM) != (kind == audio.FloatPCM) || depth.Bits != bits) {
			kindName := "integer"
			if kind == audio.FloatPCM {
				kindName = "float"
			}
			return "", audio.Encoding{}, fmt.Errorf("%s holds %d-bit %s samples, not --depth %s; use --format %s --depth %s",
				f.codec, bits, kindName, describeDepth(depth), f.container.Name(), describeDepth(depth))
		}
		return f.codec, have, nil
	}
	if set {
		return "", audio.Encoding{}, fmt.Errorf("--depth does not apply to %s", f.codec)
	}
	return f.codec, audio.Encoding{}, nil
}

// nearestDepth picks the output depth for a source depth from the depths a
// codec holds, sorted integers first (tag C: the user's choice of
// 2026-12-08). The source depth itself wins. A float source takes the float
// width nearest its own, or 24-bit integers when the codec holds no float,
// such as FLAC, ALAC and TTA; an unknown source is treated as float. An
// integer source takes the narrowest integer depth that holds it, else the
// widest. Unsigned and signed integers of one width count as one depth.
func nearestDepth(src audio.Encoding, held []audio.Encoding) (audio.Encoding, bool) {
	var ints, floats []audio.Encoding
	for _, e := range held {
		if e.Kind == audio.FloatPCM {
			floats = append(floats, e)
		} else {
			ints = append(ints, audio.Encoding{Kind: audio.SignedPCM, Bits: e.Bits})
		}
	}
	slices.SortFunc(ints, func(a, b audio.Encoding) int { return a.Bits - b.Bits })
	slices.SortFunc(floats, func(a, b audio.Encoding) int { return a.Bits - b.Bits })
	if src.Kind == 0 {
		src = audio.Encoding{Kind: audio.FloatPCM, Bits: 32}
	}
	if src.Kind == audio.FloatPCM {
		if len(floats) > 0 {
			best := floats[0]
			for _, e := range floats {
				if abs(e.Bits-src.Bits) <= abs(best.Bits-src.Bits) {
					best = e
				}
			}
			return best, true
		}
		src = floatFallback
	}
	for _, e := range ints {
		if e.Bits >= src.Bits {
			return e, true
		}
	}
	if len(ints) > 0 {
		return ints[len(ints)-1], true
	}
	if len(floats) > 0 {
		return floats[0], true
	}
	return audio.Encoding{}, false
}

func abs(v int) int { return max(v, -v) }

// containerDepths lists the depths of a container's PCM codecs, integers
// first, each width once.
func containerDepths(c media.MuxContainer) []audio.Encoding {
	var depths []audio.Encoding
	for _, id := range acceptedCodecs(c) {
		if kind, bits, _, ok := parsePCMID(id); ok {
			if kind == audio.UnsignedPCM {
				kind = audio.SignedPCM
			}
			if e := (audio.Encoding{Kind: kind, Bits: bits}); !slices.Contains(depths, e) {
				depths = append(depths, e)
			}
		}
	}
	slices.SortFunc(depths, func(a, b audio.Encoding) int {
		if (a.Kind == audio.FloatPCM) != (b.Kind == audio.FloatPCM) {
			if a.Kind == audio.FloatPCM {
				return 1
			}
			return -1
		}
		return a.Bits - b.Bits
	})
	return depths
}

// describeDepths lists depths as --depth takes them, with a run of more
// than three integer widths written as a range.
func describeDepths(held []audio.Encoding) string {
	if len(held) > 3 && held[0].Kind == audio.SignedPCM && held[len(held)-1].Kind == audio.SignedPCM &&
		held[len(held)-1].Bits-held[0].Bits == len(held)-1 {
		return fmt.Sprintf("%d- to %d-bit integer", held[0].Bits, held[len(held)-1].Bits)
	}
	names := make([]string, len(held))
	integer := true
	for i, e := range held {
		names[i] = describeDepth(e)
		integer = integer && e.Kind != audio.FloatPCM
	}
	if integer {
		return strings.Join(names, ", ") + "-bit integer"
	}
	return strings.Join(names, ", ")
}

// pcmChoice picks the PCM codec of the container for a depth: float for a
// float depth, else signed and then unsigned integers, in the container's
// byte order first. WAVE stores 8-bit samples unsigned.
func pcmChoice(c media.MuxContainer, want audio.Encoding) (media.CodecID, audio.Encoding, error) {
	order := []string{"le", "be", ""}
	if strings.HasPrefix(c.Name(), "aif") {
		order = []string{"be", "le", ""}
	}
	kinds := []string{"s", "u"}
	if want.Kind == audio.FloatPCM {
		kinds = []string{"f"}
	}
	for _, k := range kinds {
		for _, endian := range order {
			id := media.CodecID(fmt.Sprintf("pcm-%s%d%s", k, want.Bits, endian))
			if c.Accepts(id) {
				kind, bits, _, _ := parsePCMID(id)
				return id, audio.Encoding{Kind: kind, Bits: bits}, nil
			}
		}
	}
	held := make([]string, 0, 8)
	for _, e := range containerDepths(c) {
		held = append(held, describeDepth(e))
	}
	return "", audio.Encoding{}, fmt.Errorf("%s holds no PCM codec for --depth %s; it takes %s",
		c.Name(), describeDepth(want), strings.Join(held, ", "))
}

// withOptions applies codec settings to the registered codec.
func withOptions(codec media.EncodeCodec, o codecOptions) (media.EncodeCodec, error) {
	id := codec.ID()
	if o.bitrateSet && id != aac.ID && id != mp3.ID {
		return nil, fmt.Errorf("--bitrate applies to %s and %s, not %s", aac.ID, mp3.ID, id)
	}
	if o.qualitySet && id != vorbis.ID {
		return nil, fmt.Errorf("--quality applies to %s, not %s", vorbis.ID, id)
	}
	if o.dsdRateSet && id != dsd.ID {
		return nil, fmt.Errorf("--dsd-rate applies to %s, not %s", dsd.ID, id)
	}
	switch id {
	case aac.ID:
		return aac.Codec{BitrateKbps: o.bitrateKbps}, nil
	case mp3.ID:
		return mp3.Codec{BitrateKbps: o.bitrateKbps}, nil
	case vorbis.ID:
		return vorbis.Codec{Quality: o.quality}, nil
	case dsd.ID:
		return dsd.Codec{Multiple: o.dsdRate}, nil
	}
	return codec, nil
}
