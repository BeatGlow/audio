package mpegts

import (
	"bytes"
	"io"
	"math"
	"os"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/mpeg4audio"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/codec/aac"
	_ "github.com/BeatGlow/audio/media/codec/ac3"
	"github.com/BeatGlow/audio/media/container/matroska"
)

// wrapUnits carries access units in a transport stream of one audio stream,
// perPES units to a PES packet, with the PMT entry the caller gives. Each
// PES packet's PTS is that of its first unit, in 90 kHz.
func wrapUnits(typ uint8, desc []byte, streamID byte, rate, perPES int, units []media.Packet) []byte {
	var ccPAT, ccPMT, cc uint8
	pat := psiPackets(pidPAT, &ccPAT, patSection(program{1, 0x1000}))
	pmt := psiPackets(0x1000, &ccPMT, pmtSection(1, 0x100, streamSpec{typ, 0x100, desc}))
	var packets [][]byte
	for i := 0; i < len(units); i += perPES {
		var es []byte
		for _, u := range units[i:min(len(units), i+perPES)] {
			es = append(es, u.Data...)
		}
		pts := 90000 + (units[i].PTS*90000+int64(rate)/2)/int64(rate)
		packets = append(packets, packetize(0x100, &cc, pesPacket(streamID, pts, es))...)
	}
	return join(pat, pmt, packets)
}

// TestDolbySignalling carries the access units of the AC-3 and E-AC-3 fixtures
// under each way that the audio is announced: the ATSC stream types 0x81 and
// 0x87 of A/52, and the DVB private PES data of stream type 0x06 with the AC-3
// descriptor 0x6A or the enhanced AC-3 descriptor 0x7A of ETSI EN 300 468.
func TestDolbySignalling(t *testing.T) {
	for _, tc := range []struct {
		file  string
		typ   uint8
		desc  []byte
		codec media.CodecID
	}{
		{"ac3.ts", 0x81, nil, "ac3"},
		{"ac3.ts", 0x06, []byte{0x6A, 1, 0}, "ac3"},
		{"eac3.ts", 0x87, nil, "eac3"},
		{"eac3.ts", 0x06, []byte{0x0A, 4, 'e', 'n', 'g', 0, 0x7A, 2, 0, 0}, "eac3"},
	} {
		original, err := os.ReadFile("testdata/" + tc.file)
		if err != nil {
			t.Fatal(err)
		}
		d, err := Container{}.NewDemuxer(t.Context(), media.Input{Reader: bytes.NewReader(original), Size: -1}, media.DemuxOptions{})
		if err != nil {
			t.Fatal(err)
		}
		units := readAll(t, d)
		rate := d.Streams()[0].TimeBase
		for _, perPES := range []int{1, 5} {
			wrapped, err := openBytes(t, wrapUnits(tc.typ, tc.desc, 0xBD, rate, perPES, units))
			if err != nil {
				t.Fatalf("%s as %#x: %v", tc.file, tc.typ, err)
			}
			if s := wrapped.Streams(); len(s) != 1 || s[0].Codec != tc.codec {
				t.Fatalf("%s as %#x: streams %+v", tc.file, tc.typ, s)
			}
			got := readAll(t, wrapped)
			if len(got) != len(units) {
				t.Fatalf("%s as %#x: %d packets, want %d", tc.file, tc.typ, len(got), len(units))
			}
			for i, p := range got {
				// The wrapper rounds each PES packet's time to 90 kHz.
				if !bytes.Equal(p.Data, units[i].Data) || p.Duration != units[i].Duration || math.Abs(float64(p.PTS-units[i].PTS)) > 1 {
					t.Fatalf("%s as %#x, %d to a PES packet: packet %d, pts %d want %d", tc.file, tc.typ, perPES, i, p.PTS, units[i].PTS)
				}
			}
		}
	}
}

// TestDolbyStreamTypeNeedsAC3Signalling checks that private PES data without
// a descriptor that names AC-3 is not taken for audio.
func TestDolbyStreamTypeNeedsAC3Signalling(t *testing.T) {
	original, _ := os.ReadFile("testdata/ac3.ts")
	d, _ := Container{}.NewDemuxer(t.Context(), media.Input{Reader: bytes.NewReader(original), Size: -1}, media.DemuxOptions{})
	units := readAll(t, d)
	for _, desc := range [][]byte{nil, {0x59, 0}, {0x56, 0}} {
		if _, err := openBytes(t, wrapUnits(0x06, desc, 0xBD, 48000, 4, units)); err == nil {
			t.Errorf("descriptor %x: opened", desc)
		}
	}
}

func decode(t *testing.T, r io.Reader) audio.Buffer[float32] {
	t.Helper()
	rd, err := media.NewReader[float32](t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rd.Close() }()
	out := make(audio.Buffer[float32], len(rd.PCMFormat().Layout))
	buf := make(audio.Buffer[float32], len(out))
	for ch := range buf {
		buf[ch] = make([]float32, 1024)
	}
	for {
		n, err := rd.ReadFrames(buf)
		for ch := range out {
			out[ch] = append(out[ch], buf[ch][:n]...)
		}
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

// TestHEAAC carries the access units of an HE-AAC Matroska file in ADTS, which
// can name only the AAC-LC core. The demuxer finds the SBR extension in the
// first access units, so the decoded audio is that of the Matroska file.
func TestHEAAC(t *testing.T) {
	for _, name := range []string{"matroska-aac-he-v1-stereo.mka", "matroska-aac-he-v2-stereo.mka"} {
		t.Run(name, func(t *testing.T) {
			mka, err := os.ReadFile("../../../testdata/" + name)
			if err != nil {
				t.Fatal(err)
			}
			d, err := matroska.Container{}.NewDemuxer(t.Context(),
				media.Input{Reader: bytes.NewReader(mka), At: bytes.NewReader(mka), Size: int64(len(mka))}, media.DemuxOptions{})
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := mpeg4audio.ParseASC(d.Streams()[0].Config)
			if err != nil {
				t.Fatal(err)
			}
			index := uint8(mpeg4audio.FrequencyIndex(cfg.SamplingFrequency))
			var es []byte
			var ccPAT, ccPMT, cc uint8
			var packets [][]byte
			n := 0
			flush := func(pts int64) {
				packets = append(packets, packetize(0x100, &cc, pesPacket(0xC0, pts, es))...)
				es = nil
			}
			for _, p := range readAll(t, d) {
				h, err := mpeg4audio.BuildADTS(mpeg4audio.ADTSHeader{
					Profile: 1, SamplingFrequencyIndex: index, ChannelConfiguration: uint8(cfg.ChannelConfiguration),
					FrameLength: mpeg4audio.ADTSHeaderSize + len(p.Data), BufferFullness: mpeg4audio.ADTSVariableBitRateBufferFullness,
				})
				if err != nil {
					t.Fatal(err)
				}
				es = append(append(es, h...), p.Data...)
				if n++; n%8 == 0 {
					flush(90000 + int64(n-8)*1024*90000/int64(cfg.SamplingFrequency))
				}
			}
			if len(es) > 0 {
				flush(90000 + int64(n/8*8)*1024*90000/int64(cfg.SamplingFrequency))
			}
			ts := join(psiPackets(pidPAT, &ccPAT, patSection(program{1, 0x1000})),
				psiPackets(0x1000, &ccPMT, pmtSection(1, 0x100, streamSpec{typ: 0x0F, pid: 0x100})), packets)

			got, err := openBytes(t, ts)
			if err != nil {
				t.Fatal(err)
			}
			resolved, err := mpeg4audio.ParseASC(got.Streams()[0].Config)
			if err != nil || resolved.SBR != 1 {
				t.Fatalf("config %x: %+v, %v", got.Streams()[0].Config, resolved, err)
			}
			want := decode(t, bytes.NewReader(mka))
			have := decode(t, bytes.NewReader(ts))
			// The Matroska file trims the decoder's delay, which ADTS does not
			// carry, so the transport stream's audio starts with it.
			skip := len(have[0]) - len(want[0])
			if len(have) != len(want) || skip < 0 || skip > 4096 {
				t.Fatalf("decoded %d channels of %d frames, want %d of %d", len(have), len(have[0]), len(want), len(want[0]))
			}
			for ch := range want {
				for i := range want[ch] {
					if have[ch][skip+i] != want[ch][i] {
						t.Fatalf("channel %d frame %d: %v, want %v", ch, i, have[ch][skip+i], want[ch][i])
					}
				}
			}
		})
	}
}
