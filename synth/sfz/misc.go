package sfz

import (
	"math"
	"strconv"
	"strings"

	"github.com/BeatGlow/audio/synth"
)

// maxOffTime caps off_time, in seconds.
const maxOffTime = 100

// offMode reads off_mode and off_time: how a voice ends when another group
// cuts it through off_by. fast, the default, is the engine's short cut fade;
// normal is the release of the volume envelope; time (ARIA) fades over
// off_time. ARIA documents time with a 6 ms off_time as its actual default,
// which is what fast plays as here, so an absent off_mode stays fast. An
// off_time without off_mode=time is ignored.
func (p *parser) offMode(c *conv, r *synth.Region) {
	mode, ok := c.get("off_mode")
	if ok {
		switch strings.ToLower(strings.TrimSpace(mode)) {
		case "fast":
		case "normal":
			r.OffMode = synth.OffModeNormal
		case "time":
			r.OffMode = synth.OffModeTime
			r.OffTime = clamp(c.num("off_time", 0.006), 0, maxOffTime)
		default:
			bump(&p.l.info.Invalid, "off_mode")
		}
	}
	if c.has("off_time") {
		c.used["off_time"] = true
	}
}

// setCC reads set_ccN and set_hdccN of the <control> header into
// [synth.Preset.Controllers]. set_ccN is an integer 0 to 127 and set_hdccN a
// value 0 to 1. Controllers above 127 have no value in the engine and are
// reported, as are values that are not numbers. A later opcode for the same
// controller replaces the earlier one.
func (p *parser) setCC(name, value string) {
	hd := strings.HasPrefix(name, "set_hdcc")
	digits := strings.TrimPrefix(strings.TrimPrefix(name, "set_hdcc"), "set_cc")
	n, err := strconv.Atoi(digits)
	v, ok := parseNum(value)
	switch {
	case err != nil || n < 0 || n > 127:
		bump(&p.l.info.Unsupported, "set_cc")
		return
	case !ok:
		bump(&p.l.info.Invalid, name)
		return
	}
	if hd {
		v = clamp(v, 0, 1)
	} else {
		v = math.Round(clamp(v, 0, 127)) / 127
	}
	for i := range p.preset.Controllers {
		if p.preset.Controllers[i].Controller == uint8(n) {
			p.preset.Controllers[i].Value = v
			return
		}
	}
	p.preset.Controllers = append(p.preset.Controllers, synth.ControllerValue{Controller: uint8(n), Value: v})
}
