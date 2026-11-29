/*
   Copyright Mycophonic.
   Portions Copyright (c) 2011 Apple Inc. All rights reserved.

   Ported from matrix_dec.c of the Apple Lossless Audio Codec reference
   implementation, licensed under the Apache License, Version 2.0.

   Modified for BeatGlow.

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

// RestoreMono reattaches the low bits and keeps the native signed PCM width.
func RestoreMono(samples []int32, depth uint8, low []uint16, bytesShifted int) {
	widthShift := 32 - depth
	if bytesShifted == 0 {
		for i, sample := range samples {
			samples[i] = sample << widthShift >> widthShift
		}
		return
	}
	low = low[:len(samples)]
	shift := bytesShifted * 8
	for i, sample := range samples {
		samples[i] = ((sample << shift) | int32(low[i])) << widthShift >> widthShift
	}
}

// RestoreStereo inverts the ALAC stereo matrix in place.
func RestoreStereo(left, right []int32, depth uint8, mixBits, mixRes int32, low []uint16, bytesShifted int) {
	right = right[:len(left):len(right)]
	if bytesShifted == 0 {
		unmix(left, right, 32-depth, uint32(mixBits), mixRes)
		return
	}
	widthShift := 32 - depth
	shift := bytesShifted * 8
	low = low[:len(left)*2]
	for i, u := range left {
		v := right[i]
		l, r := u, v
		if mixRes != 0 {
			l = u + v - ((mixRes * v) >> uint32(mixBits))
			r = l - v
		}
		left[i] = ((l << shift) | int32(low[i*2])) << widthShift >> widthShift
		right[i] = ((r << shift) | int32(low[i*2+1])) << widthShift >> widthShift
	}
}

func unmix(left, right []int32, widthShift uint8, mixBits uint32, mixRes int32) {
	if mixRes == 0 {
		for i, u := range left {
			left[i], right[i] = u<<widthShift>>widthShift, right[i]<<widthShift>>widthShift
		}
		return
	}
	n := unmixSIMD(left, right, widthShift, mixBits, mixRes)
	left, right = left[n:], right[n:]
	for i, u := range left {
		v := right[i]
		l := u + v - ((mixRes * v) >> mixBits)
		left[i], right[i] = l<<widthShift>>widthShift, (l-v)<<widthShift>>widthShift
	}
}
