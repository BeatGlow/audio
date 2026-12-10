// Package sacd reads Super Audio CD images and discs.
//
// The input is an ISO image with plain, 2064-byte or 2054-byte sectors, a disc
// device that exposes decrypted sectors, or a [Remote] handle to a compatible
// SACD Ripper server. The demuxer yields one packet per frame, a seventy-fifth
// of a second long, in ticks of the one-bit sample rate.
//
// A stereo area and a multichannel area each become a stream, selected by
// [Areas]. A DSD area yields packed DSD packets of channel-interleaved bytes. A
// DST area yields one DST frame per packet, and a frame the disc lacks is an
// empty packet, which stands for silence. Seeking is exact to the frame and does
// not read the sectors before the target.
//
// Track selection picks one numbered track of each area, or the audio before the
// first track with track 0. The metadata holds the track count and the selected
// track number.
package sacd
