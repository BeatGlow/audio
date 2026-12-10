package golden_test

import (
	"bytes"
	"context"
	"fmt"
	"testing"
)

func TestFixtures(t *testing.T) {
	skipUnderRace(t)
	fixtures, references := inventory(t)
	t.Logf("%d fixtures, %d reference and note files", len(fixtures), references)
	if len(fixtures) == 0 {
		t.Fatal("no fixtures found")
	}
	t.Run("all", func(t *testing.T) {
		for _, f := range fixtures {
			t.Run(f.path, func(t *testing.T) {
				t.Parallel()
				r := newRecord()
				stored := readFixture(t, f.path)
				r.set("fixture.kind", string(f.kind))
				r.set("fixture.bytes", len(stored))
				r.set("fixture.sha256", digest(stored))
				data := f.content(t)
				switch f.kind {
				case alacFixture, opusFixture:
					// The stored bytes are not an input of the public API.
					recordRejected(t, r, stored)
					recordPacketDecode(t, r, f.packets(t))
				case dtsFixture:
					recordInput(t, r, source{data: data}, data)
					recordPacketDecode(t, r, f.packets(t))
				case gzipFixture:
					recordRejected(t, r, stored)
					recordInput(t, r, source{data: data}, data)
					recordTracks(t, r, source{data: data})
				default:
					recordInput(t, r, source{data: data}, data)
				}
				check(t, f.recordName(), r)
			})
		}
	})
	if !t.Failed() && !filtered() {
		checkStrayRecords(t, "fixtures")
	}
}

func recordRejected(t *testing.T, r *record, data []byte) {
	t.Helper()
	ctx := context.Background()
	r.set("stored.open", openOutcome(ctx, source{data: data}, openOptions{}))
}

func recordInput(t *testing.T, r *record, in source, data []byte) {
	t.Helper()
	ctx := context.Background()

	codec, rate := api.inspect(in)
	r.set("inspect", fmt.Sprintf("codec=%q rate=%d", codec, rate))
	forward := in
	forward.forwardOnly = true
	codec, rate = api.inspect(forward)
	r.set("inspect.forward", fmt.Sprintf("codec=%q rate=%d", codec, rate))
	meta, err := api.readMetadata(ctx, data)
	r.set("read-metadata.error", api.errorClasses(err))
	recordMetadata(r, "read-metadata", meta)

	s, err := api.open(ctx, in, openOptions{})
	if err != nil {
		r.set("open.error", api.errorClasses(err))
		r.set("open.forward", openOutcome(ctx, forward, openOptions{}))
		recordDamage(t, r, in, data)
		return
	}
	r.set("open.error", "ok")
	d := s.describe()
	recordDescription(r, "open", d)
	recordMetadata(r, "metadata.open", s.metadata())
	linear := drain(s)
	recordPCM(r, "decode", linear)
	recordMetadata(r, "metadata.end", s.metadata())
	recordUpdates(r, "updates", s.updates())
	r.set("decode.after-end", readOnce(s))
	r.set("close", api.errorClasses(s.close()))
	r.set("close.again", api.errorClasses(s.close()))
	r.set("close.read-after", readOnce(s))

	again := mustOpen(t, ctx, in, openOptions{})
	blocks := drainBlocks(again)
	_ = again.close()
	if blocks.summary() == linear.summary() {
		r.set("decode.next-block", "same-as-decode")
	} else {
		r.set("decode.next-block", blocks.summary())
	}

	recordForward(r, "forward", forward, linear)
	recordSeeks(t, r, "seek", in, openOptions{}, d, linear)

	for _, conversion := range []struct {
		name    string
		samples sampleType
	}{{"float32", float32Samples}, {"int16", int16Samples}} {
		s, err := api.open(ctx, in, openOptions{samples: conversion.samples})
		if err != nil {
			r.set("convert."+conversion.name+".error", api.errorClasses(err))
			continue
		}
		r.set("convert."+conversion.name+".format", formatString(s.describe().format))
		recordPCM(r, "convert."+conversion.name, drainUpTo(s, longStream))
		_ = s.close()
	}

	target := 48000
	if d.format.rate == target {
		target = 44100
	}
	options := openOptions{rate: &target}
	if s, err := api.open(ctx, in, options); err != nil {
		r.set("resample.error", api.errorClasses(err))
	} else {
		resampled := s.describe()
		recordDescription(r, "resample", resampled)
		p := drainUpTo(s, longStream)
		_ = s.close()
		recordPCM(r, "resample.decode", p)
		recordSeeks(t, r, "resample.seek", in, options, resampled, p)
	}

	recordDamage(t, r, in, data)
}

func mustOpen(t *testing.T, ctx context.Context, in source, options openOptions) stream {
	t.Helper()
	s, err := api.open(ctx, in, options)
	if err != nil {
		t.Fatalf("second open failed: %v", err)
	}
	return s
}

func recordForward(r *record, prefix string, in source, linear pcm) {
	s, err := api.open(context.Background(), in, openOptions{})
	if err != nil {
		r.set(prefix+".error", api.errorClasses(err))
		return
	}
	d := s.describe()
	r.set(prefix+".can-seek", d.canSeek)
	r.set(prefix+".frame-count", countString(d))
	p := drain(s)
	if p.summary() == linear.summary() {
		r.set(prefix+".decode", "same-as-decode")
	} else {
		r.set(prefix+".decode", p.summary())
	}
	if d.canSeek {
		r.set(prefix+".seek-to-start", api.errorClasses(s.seek(0)))
		r.set(prefix+".after-seek", readOnce(s))
	}
	_ = s.close()
}

// recordSeeks moves one decoder backwards and forwards and hashes everything
// that follows each position.
func recordSeeks(t *testing.T, r *record, prefix string, in source, options openOptions, d description, linear pcm) {
	t.Helper()
	if !d.canSeek {
		return
	}
	ctx := context.Background()
	s := mustOpen(t, ctx, in, options)
	defer func() { _ = s.close() }()
	length := int64(linear.frames)
	if d.hasCount {
		length = d.frameCount
	}
	frameBytes := 0
	if linear.frames > 0 {
		frameBytes = len(linear.data) / linear.frames
	}
	positions := []struct {
		name  string
		frame int64
	}{
		{"middle", length/2 + 1},
		{"one", 1},
		{"last", length - 1},
		{"start", 0},
		{"third", length / 3},
		{"end", length},
		{"past-end", length + 1},
		{"negative", -1},
		{"recover", length / 4},
	}
	for _, position := range positions {
		key := prefix + "." + position.name
		err := s.seek(position.frame)
		r.set(key, fmt.Sprintf("frame=%d error=%s", position.frame, api.errorClasses(err)))
		if err != nil {
			continue
		}
		if updates := s.updates(); len(updates) != 0 {
			r.set(key+".update", fmt.Sprintf("count=%d frame=%d exact=%t",
				len(updates), updates[0].frame, updates[0].exact))
		}
		limit := frameCap
		if linear.frames >= longStream {
			limit = longTail
		}
		p := drainUpTo(s, limit)
		recordPCM(r, key+".tail", p)
		r.set(key+".tail.matches-linear", matchesLinear(linear, p, position.frame, frameBytes))
	}
}

// recordDamage covers truncated input, a leading ID3 tag, options a format may
// reject and cancellation.
func recordDamage(t *testing.T, r *record, in source, data []byte) {
	t.Helper()
	ctx := context.Background()
	sizes := []int{0, 1, 4, 16, 64, len(data) / 4, len(data) / 2, len(data) * 9 / 10, len(data) - 1}
	names := []string{"0", "1", "4", "16", "64", "quarter", "half", "nine-tenths", "minus-one"}
	for i, size := range sizes {
		if size < 0 || size > len(data) {
			continue
		}
		short := source{data: data[:size]}
		key := "truncated." + names[i]
		r.set(key+".open", openOutcome(ctx, short, openOptions{}))
		codec, rate := api.inspect(short)
		_, err := api.readMetadata(ctx, data[:size])
		r.set(key+".inspect", fmt.Sprintf("codec=%q rate=%d metadata-error=%s", codec, rate, api.errorClasses(err)))
	}

	tagged := append(bytes.Clone(leadingID3), data...)
	r.set("id3-prefix.open", openOutcome(ctx, source{data: tagged}, openOptions{}))
	r.set("id3-prefix.forward", openOutcome(ctx, source{data: tagged, forwardOnly: true}, openOptions{}))
	codec, rate := api.inspect(source{data: tagged})
	r.set("id3-prefix.inspect", fmt.Sprintf("codec=%q rate=%d", codec, rate))
	meta, err := api.readMetadata(ctx, tagged)
	r.set("id3-prefix.read-metadata.error", api.errorClasses(err))
	recordMetadata(r, "id3-prefix.read-metadata", meta)
	if s, err := api.open(ctx, source{data: tagged}, openOptions{}); err == nil {
		recordMetadata(r, "id3-prefix.metadata", s.metadata())
		_ = s.close()
	}

	track := 1
	r.set("option.track-1", openOutcome(ctx, in, openOptions{track: &track}))
	limit := 1
	r.set("option.packet-limit-1", openOutcome(ctx, in, openOptions{packetLimit: &limit}))

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	r.set("canceled.open", openOutcome(canceled, in, openOptions{}))
	_, err = api.readMetadata(canceled, data)
	r.set("canceled.read-metadata", api.errorClasses(err))
	live, stop := context.WithCancel(ctx)
	defer stop()
	if s, err := api.open(live, in, openOptions{}); err == nil {
		_, _ = s.read(1)
		stop()
		r.set("canceled.read", readOnce(s))
		if s.describe().canSeek {
			r.set("canceled.seek", api.errorClasses(s.seek(0)))
		}
		r.set("canceled.close", api.errorClasses(s.close()))
	}
}

// matchesLinear reports whether the audio after a seek equals the same range
// of the linear decode. A position outside that decode gives "uncompared".
func matchesLinear(linear, tail pcm, frame int64, frameBytes int) string {
	if frame < 0 || frame > int64(linear.frames) {
		return "uncompared"
	}
	want := linear.data[int(frame)*frameBytes:]
	switch tail.end {
	case "limit":
		// Compare as far as the linear decode reaches.
		n := min(len(want), len(tail.data))
		return fmt.Sprint(bytes.Equal(want[:n], tail.data[:n]))
	default:
		return fmt.Sprint(bytes.Equal(want, tail.data))
	}
}

func recordPacketDecode(t *testing.T, r *record, packets packetStream) {
	t.Helper()
	s, err := api.openPackets(context.Background(), packets)
	if err != nil {
		r.set("packets.open.error", api.errorClasses(err))
		return
	}
	r.set("packets.open.error", "ok")
	r.set("packets.format", formatString(s.describe().format))
	recordPCM(r, "packets.decode", drain(s))
	_ = s.close()
}
