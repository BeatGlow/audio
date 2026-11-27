// SPDX-FileCopyrightText: 2026 The Pion community <https://pion.ly>
// SPDX-License-Identifier: MIT

package silk

import "errors"

var (
	errUnsupportedSilkFrameDuration = errors.New("unsupported silk frame duration")
	errOutBufferTooSmall            = errors.New("out isn't large enough")
)
