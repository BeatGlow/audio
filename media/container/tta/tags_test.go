package tta_test

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/BeatGlow/audio/media"
)

// apeTag builds an APEv2 tag with a header and a footer from text items.
func apeTag(items ...[2]string) []byte {
	var body []byte
	for _, it := range items {
		body = binary.LittleEndian.AppendUint32(body, uint32(len(it[1])))
		body = binary.LittleEndian.AppendUint32(body, 0)
		body = append(body, it[0]...)
		body = append(body, 0)
		body = append(body, it[1]...)
	}
	part := func(flags uint32) []byte {
		b := []byte("APETAGEX")
		b = binary.LittleEndian.AppendUint32(b, 2000)
		b = binary.LittleEndian.AppendUint32(b, uint32(len(body)+32))
		b = binary.LittleEndian.AppendUint32(b, uint32(len(items)))
		b = binary.LittleEndian.AppendUint32(b, flags)
		return append(b, make([]byte, 8)...)
	}
	out := append(part(0xa0000000), body...)
	return append(out, part(0x80000000)...)
}

// id3v1 builds an ID3v1 tag.
func id3v1(title, artist string) []byte {
	b := make([]byte, 128)
	copy(b, "TAG")
	copy(b[3:33], title)
	copy(b[33:63], artist)
	b[127] = 255
	return b
}

func leadingID3(title string) []byte {
	// ID3v2.3 with one TIT2 frame in ISO-8859-1.
	frame := append([]byte("TIT2"), 0, 0, 0, byte(len(title)+1), 0, 0, 0)
	frame = append(frame, title...)
	tag := []byte{'I', 'D', '3', 3, 0, 0, 0, 0, 0, byte(len(frame))}
	return append(tag, frame...)
}

func TestTrailingTags(t *testing.T) {
	plain := stripAPE(t, readFile(t, "stereo-16-4097.tta"))
	for _, tc := range []struct {
		name  string
		file  []byte
		title string
	}{
		{"ffmpeg encoder tag", readFile(t, "stereo-16-4097.tta"), ""},
		{"APEv2", append(bytes.Clone(plain), apeTag([2]string{"Title", "Ape title"}, [2]string{"Artist", "Ape artist"})...), "Ape title"},
		{"ID3v1", append(bytes.Clone(plain), id3v1("V1 title", "V1 artist")...), "V1 title"},
		{"APEv2 then ID3v1", append(append(bytes.Clone(plain), apeTag([2]string{"Title", "Ape title"})...), id3v1("V1 title", "")...), "Ape title"},
		{"ID3v2 first", append(leadingID3("Leading title"), plain...), "Leading title"},
		{"ID3v2 and APEv2", append(append(leadingID3("Leading title"), plain...), apeTag([2]string{"Album", "Ape album"})...), "Leading title"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, forward := range []bool{false, true} {
				var r interface{ Read([]byte) (int, error) } = bytes.NewReader(tc.file)
				if forward {
					r = onlyReader{r}
				}
				rd, err := media.NewReader[int32](t.Context(), r)
				if err != nil {
					t.Fatalf("forward=%v: %v", forward, err)
				}
				got := rd.Metadata()
				_ = rd.Close()
				if forward && tc.name != "ID3v2 first" && tc.name != "ID3v2 and APEv2" {
					continue // Trailing tags need random access.
				}
				if got.Title() != tc.title {
					t.Errorf("forward=%v: title %q, want %q", forward, got.Title(), tc.title)
				}
			}
			// The audio is the same with any tag.
			_, p, err := planes(t, bytes.NewReader(tc.file))
			if err != nil {
				t.Fatal(err)
			}
			_, want, _ := planes(t, bytes.NewReader(plain))
			if !equalPlanes(p, want) {
				t.Error("the PCM changed")
			}
		})
	}
	t.Run("album from APEv2 under a leading tag", func(t *testing.T) {
		rd, err := media.NewReader[int32](t.Context(), bytes.NewReader(
			append(append(leadingID3("Leading title"), plain...), apeTag([2]string{"Album", "Ape album"})...)))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rd.Close() }()
		if got := rd.Metadata().Album(); got != "Ape album" {
			t.Errorf("album %q", got)
		}
	})
}

func TestFFmpegEncoderTag(t *testing.T) {
	rd, err := media.NewReader[int32](t.Context(), bytes.NewReader(readFile(t, "stereo-16-4097.tta")))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rd.Close() }()
	var found bool
	for _, st := range rd.Metadata().SourceTags() {
		if st.Name == "encoder" || st.Name == "ENCODER" || st.Name == "Encoder" {
			found = true
		}
	}
	if !found {
		t.Errorf("tags %+v hold no encoder item", rd.Metadata().SourceTags())
	}
}
