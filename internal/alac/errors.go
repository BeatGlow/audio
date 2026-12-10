/*
   Copyright Mycophonic.

   Licensed under the Apache License, Version 2.0 (the "License");
   you may not use this file except in compliance with the License.
   You may obtain a copy of the License at

       http://www.apache.org/licenses/LICENSE-2.0

   Unless required by applicable law or agreed to in writing, software
   distributed under the License is distributed on an "AS IS" BASIS,
   WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
   See the License for the specific language governing permissions and
   limitations under the License.
*/

package alac

import (
	"errors"

	"github.com/BeatGlow/audio/media"
)

// ALAC decoder error sentinels.
//
//revive:disable:exported
var (
	ErrUnsupportedElement = errors.New("alac: unsupported element type (CCE/PCE)")
	ErrInvalidHeader      = media.Corruptf("alac: invalid frame header")
	ErrInvalidShift       = media.Corruptf("alac: invalid bytesShifted value")
	ErrBitstreamOverrun   = media.Corruptf("alac: bitstream overrun")
	ErrSampleOverrun      = media.Corruptf("alac: sample count exceeds buffer")
	ErrBitDepth           = errors.New("alac: unsupported bit depth")
	ErrChannels           = errors.New("alac: channel count out of range")
	ErrFrameLength        = errors.New("alac: frame length out of range")
	ErrSampleRate         = errors.New("alac: sample rate is zero")
	ErrMissingChannels    = media.Corruptf("alac: fewer channels decoded than declared")
	ErrElementLayout      = media.Corruptf("alac: channel pair element past the channel layout")
)
