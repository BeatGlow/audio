// Command s3m-verification renders playback from the pinned S3M corpus.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/test/internal/demoplay"
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/s3m"
)

//go:embed corpus.json suite.json
var documents embed.FS

type chartTrack struct {
	Rank   int    `json:"rank"`
	ID     int    `json:"archive_id"`
	Title  string `json:"title"`
	SHA256 string `json:"sha256"`
}

func main() {
	corpus := flag.String("corpus", "", "directory containing the pinned archive files named by archive ID")
	demo := flag.String("demo", "", "directory for the rank-one WAV excerpts")
	opl := flag.String("opl-fixture", "", "path to the pinned AdlibZeroVolumeNote.s3m fixture")
	suite := flag.String("fixtures", "", "directory containing the pinned OpenMPT fixtures")
	references := flag.String("references", "", "directory containing sbpro, gus and openmpt captures")
	flag.Parse()
	if err := run(*corpus, *demo, *opl, *suite, *references); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(corpus, demo, opl, suite, references string) error {
	if corpus == "" || demo == "" && references == "" {
		return errors.New("specify -corpus and either -demo or -references")
	}
	data, err := documents.ReadFile("corpus.json")
	if err != nil {
		return err
	}
	var chart []chartTrack
	if err := json.Unmarshal(data, &chart); err != nil {
		return err
	}
	if len(chart) == 0 || chart[0].Rank != 1 {
		return errors.New("the corpus manifest is missing the rank-one module")
	}
	if demo != "" {
		if err := renderDemos(corpus, demo, opl, suite, chart[0]); err != nil {
			return err
		}
	}
	if references != "" {
		return audit(corpus, suite, references, chart)
	}
	return nil
}

func renderDemos(corpus, demo, opl, suite string, track chartTrack) error {
	m, err := parsePinned(filepath.Join(corpus, fmt.Sprintf("%d.s3m", track.ID)), track.SHA256)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(demo, 0o755); err != nil {
		return err
	}
	type passage struct {
		module        *s3m.Module
		name          string
		title         string
		start, length time.Duration
		gain          float64
	}
	passages := []passage{{
		m,
		"unreal-2-pm",
		track.Title,
		55614 * time.Millisecond,
		20 * time.Second,
		.65,
	}}
	if opl != "" {
		adlib, err := loadAdLibDemo(opl)
		if err != nil {
			return err
		}
		passages = append(
			passages,
			passage{
				adlib,
				"adlib-zero-volume-note",
				"AdlibZeroVolumeNote",
				0,
				4 * time.Second,
				1,
			},
		)
	}
	if suite != "" {
		fixtures, err := loadFixtureManifest()
		if err != nil {
			return err
		}
		for _, fixture := range fixtures {
			var name string
			var seconds time.Duration
			switch fixture.Filename {
			case "TonePortamentoWithAdlibNote.s3m":
				name, seconds = "adlib-portamento", 6400*time.Millisecond
			case "RetrigSlide.s3m":
				name, seconds = "adlib-and-pcm-retrigger", 1600*time.Millisecond
			default:
				continue
			}
			m, err := parsePinned(filepath.Join(suite, fixture.Filename), fixture.SHA256)
			if err != nil {
				return err
			}
			passages = append(passages, passage{
				m,
				name,
				fixture.Filename,
				0,
				seconds,
				.8,
			})
		}
	}
	for _, rate := range []int{44100, 48000} {
		for _, passage := range passages {
			name := filepath.Join(demo, fmt.Sprintf("%s-%d.wav", passage.name, rate))
			if err := writeDemo(passage.module, name, rate, passage.start, passage.length, passage.gain); err != nil {
				return err
			}
			fmt.Printf("%s at %d Hz, identical WAV at read sizes 113 and 1024: %s\n", passage.title, rate, name)
		}
	}
	return nil
}

func loadAdLibDemo(name string) (*s3m.Module, error) {
	const expected = "db29976af4490ecb629fda7d8f37369e9c1aac0caa64b6b49ba5bfcbdc3b4c59"
	return parsePinned(name, expected)
}

func parsePinned(name, sha string) (*s3m.Module, error) {
	data, err := os.ReadFile(name)
	if err != nil {
		return nil, err
	}
	if fmt.Sprintf("%x", sha256.Sum256(data)) != sha {
		return nil, fmt.Errorf("%s has the wrong SHA-256", name)
	}
	return s3m.Parse(data)
}

func writeDemo(m *s3m.Module, name string, rate int, start, duration time.Duration, gain float64) error {
	phrase := func(format audio.Format) (audio.Source[float32], int, error) {
		r, config, err := s3m.NewReplay[float32](m, s3m.WithClock(s3m.GravisClock))
		if err != nil {
			return nil, 0, err
		}
		config.MixGain = gain
		player, err := sequencer.NewReplayPlayer(format, r, config)
		if err != nil {
			return nil, 0, err
		}
		_, err = player.SeekTime(start)
		frames := int(duration * time.Duration(format.RateHz) / time.Second)
		if start > 0 {
			return &previewFade{
				Source: player,
				total:  frames,
				width:  format.RateHz / 100,
			}, frames, err
		}
		return player, frames, err
	}
	var first, second bytes.Buffer
	ctx := context.Background()
	if err := demoplay.RenderWAVAt(ctx, &first, rate, 113, phrase); err != nil {
		return err
	}
	if err := demoplay.RenderWAVAt(ctx, &second, rate, 1024, phrase); err != nil {
		return err
	}
	if !bytes.Equal(first.Bytes(), second.Bytes()) {
		return fmt.Errorf("%d Hz: WAV changes with read size", rate)
	}
	return os.WriteFile(name, first.Bytes(), 0o644)
}

type previewFade struct {
	audio.Source[float32]
	position, total, width int
}

func (p *previewFade) ReadFrames(dst audio.Buffer[float32]) (int, error) {
	n, err := p.Source.ReadFrames(dst)
	for i := range n {
		at := p.position + i
		gain := float32(max(0, min(p.width, at, p.total-1-at))) / float32(p.width)
		for _, plane := range dst {
			plane[i] *= gain
		}
	}
	p.position += n
	return n, err
}
