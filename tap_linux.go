//go:build linux && (arm64 || amd64)

package audio

import (
	"context"
	"fmt"
	"sync"
	"syscall"

	"github.com/ebitengine/purego"
)

const (
	alsaTapCapture     = 1  // SND_PCM_STREAM_CAPTURE
	alsaTapNonblock    = 1  // SND_PCM_NONBLOCK
	alsaTapInterleaved = 3  // SND_PCM_ACCESS_RW_INTERLEAVED
	alsaTapS32LE       = 10 // SND_PCM_FORMAT_S32_LE

	alsaTapWaitMillis = 20
)

type alsaTapAPI struct {
	open      func(*uintptr, string, int32, int32) int32
	close     func(uintptr) int32
	setParams func(uintptr, int32, int32, uint32, uint32, int32, uint32) int32
	start     func(uintptr) int32
	readi     func(uintptr, *int32, uint) int
	wait      func(uintptr, int32) int32
	recover   func(uintptr, int32, int32) int32
}

var loadALSATap = sync.OnceValues(func() (*alsaTapAPI, error) {
	library, err := purego.Dlopen("libasound.so.2", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil, fmt.Errorf("load ALSA capture library: %w", err)
	}
	api := &alsaTapAPI{}
	for _, fn := range []struct {
		name string
		ptr  any
	}{
		{"snd_pcm_open", &api.open},
		{"snd_pcm_close", &api.close},
		{"snd_pcm_set_params", &api.setParams},
		{"snd_pcm_start", &api.start},
		{"snd_pcm_readi", &api.readi},
		{"snd_pcm_wait", &api.wait},
		{"snd_pcm_recover", &api.recover},
	} {
		address, err := purego.Dlsym(library, fn.name)
		if err != nil {
			_ = purego.Dlclose(library)
			return nil, fmt.Errorf("load ALSA capture function %s: %w", fn.name, err)
		}
		purego.RegisterFunc(fn.ptr, address)
	}
	return api, nil
})

type alsaTapPCM struct {
	api    *alsaTapAPI
	handle uintptr
}

func openTapPCM() (tapPCM, error) {
	api, err := loadALSATap()
	if err != nil {
		return nil, err
	}
	pcm := &alsaTapPCM{api: api}
	if result := api.open(&pcm.handle, "tap", alsaTapCapture, alsaTapNonblock); result < 0 {
		return nil, alsaTapError("open", int(result))
	}
	if result := api.setParams(pcm.handle, alsaTapS32LE, alsaTapInterleaved, tapChannels, TapSampleRate, 0, tapBufferTimeUS); result < 0 {
		_ = pcm.close()
		return nil, alsaTapError("configure", int(result))
	}
	if result := api.start(pcm.handle); result < 0 {
		_ = pcm.close()
		return nil, alsaTapError("start", int(result))
	}
	return pcm, nil
}

func (p *alsaTapPCM) readFrames(ctx context.Context, dst []int32) (int, error) {
	for ctx.Err() == nil {
		n := p.api.readi(p.handle, &dst[0], uint(len(dst)/tapChannels))
		switch n {
		case -int(syscall.EINTR):
			continue
		case 0, -int(syscall.EAGAIN):
			result := p.api.wait(p.handle, alsaTapWaitMillis)
			if result < 0 && result != -int32(syscall.EINTR) && result != -int32(syscall.EAGAIN) {
				if result != -int32(syscall.EPIPE) {
					return 0, alsaTapError("wait for", int(result))
				}
				if err := p.recoverPCM(result); err != nil {
					return 0, fmt.Errorf("wait for ALSA PCM tap: %w", err)
				}
				return 0, errTapDiscontinuity
			}
		default:
			if n < 0 {
				if n != -int(syscall.EPIPE) {
					return 0, alsaTapError("read", n)
				}
				if err := p.recoverPCM(int32(n)); err != nil {
					return 0, fmt.Errorf("read ALSA PCM tap: %w", err)
				}
				return 0, errTapDiscontinuity
			}
			return n, nil
		}
	}
	return 0, ctx.Err()
}

func (p *alsaTapPCM) recoverPCM(code int32) error {
	if result := p.api.recover(p.handle, code, 1); result < 0 {
		return alsaTapError("recover", int(result))
	}
	return nil
}

func (p *alsaTapPCM) close() error {
	if result := p.api.close(p.handle); result < 0 {
		return alsaTapError("close", int(result))
	}
	return nil
}

func alsaTapError(operation string, code int) error {
	return fmt.Errorf("%s ALSA PCM tap: %w", operation, syscall.Errno(-code))
}
