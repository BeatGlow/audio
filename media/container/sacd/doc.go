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
//
// Probing reads 8 bytes at each of three candidate offsets for the master
// TOC signature at sector 510. The container is a [media.DeepProber], so
// [media.Probe] and [media.NewReader] look there only after every other
// format. Under [media.Probe] the three offsets cost one cached read. A
// [Remote] handle is claimed by its type and reads nothing. Opening needs
// random access. It reads the master TOC (10 sectors), the area TOC of each of the two areas (up to 128
// sectors each, 2048 bytes a sector) and the first audio sector of each
// area, and up to 256 sectors when the first ones carry no frame. The cost
// does not depend on the image size. The metadata is the track count, which
// [media.MetadataNone] skips, and there is no artwork. There is no
// [media.StreamLengther], because the TOC gives the length. Sector 510 lies
// beyond the 64 KiB window, so forward-only input is not recognized.
package sacd
