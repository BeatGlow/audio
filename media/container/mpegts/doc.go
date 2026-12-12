// Package mpegts reads the audio of MPEG-2 transport streams.
//
// The transport stream is the one of ISO/IEC 13818-1, also published as ITU-T
// H.222.0, as internet radio, HLS segments, broadcast captures and BDAV (M2TS)
// files carry it. The demuxer accepts packets of 188 bytes and, for M2TS,
// packets of 192 bytes whose 4-byte TP_extra_header comes first. That header
// is not part of ISO/IEC 13818-1 and the demuxer ignores its contents. It
// reads forward only, so any input works, and it does not seek. A stream has no
// index, so no stream has a length.
//
// The demuxer follows the first program of the first Program Association
// Table (clause 2.4.4.3) and reads that program's Program Map Table (clause
// 2.4.4.8). It checks the CRC_32 of each section and ignores a section that
// fails. Each elementary stream of a supported audio type becomes a
// [media.Stream], in the order its first access unit is found. Video, data and
// unsupported audio streams are skipped. These stream types carry audio:
//
//   - 0x03 and 0x04, MPEG-1 and MPEG-2 audio. Layer III is the codec "mp3".
//     Layer II is recognized and reported as unsupported, because no decoder
//     exists.
//   - 0x0F, AAC in ADTS. The demuxer strips each ADTS header and builds the
//     AudioSpecificConfig as the adts container does, and also looks for
//     implicit SBR in the first access units, as the Matroska reader does for
//     HE-AAC. Only AAC-LC with one raw data block per frame and one to six
//     channels is supported.
//   - 0x11, AAC in LATM and LOAS, through the latm package.
//   - 0x81 and 0x87, AC-3 and E-AC-3 as ATSC A/52 defines them, and stream
//     type 0x06 (private PES data) with the AC-3 descriptor 0x6A or the
//     enhanced AC-3 descriptor 0x7A of ETSI EN 300 468, annex D. The syncframe
//     decides the codec, as in the ac3 container.
//
// Private PES data (0x06) without one of those descriptors names no codec, and
// the demuxer does not guess from the bytes. That matters for the M2TS files
// that ffmpeg writes for AAC and MP3, which use 0x06 with no descriptor.
//
// A packet is one access unit: an ADTS or LATM frame without its header, a
// whole MPEG audio frame, an AC-3 syncframe, or an E-AC-3 independent syncframe
// with its dependent ones. Ticks are samples of the stream's own clock, which
// is its sampling rate, and the packet's duration is the samples it holds. The
// PES PTS (33 bits, 90 kHz) of the first access unit that starts in a PES
// packet, as clause 2.4.3.7 defines it, sets the time of that unit. The units
// that follow in the same PES packet are placed one after another. The first
// PTS of the first audio stream maps to tick 0 for every stream, so the
// offsets between streams stay. PTS wrap-around is handled.
//
// A transport error, a continuity_counter gap (clause 2.4.3.3), a duplicate
// beyond the one the standard allows, a discontinuity_indicator (clause
// 2.4.3.5) or lost packet sync drops the PES packet and the partial access
// unit in progress on the affected PID, and the demuxer resumes at the next
// PES packet start. A PTS that moves by more than one second from where the
// previous unit ended is a discontinuity as well. The packet that follows
// carries the new PTS, relative to the same origin, so the jump is visible to
// a caller. [media.Packet] has no field that marks a discontinuity.
//
// Opening reads ahead until the PMT is known and the first access units of
// every audio stream, up to 16 for AAC, are seen, bounded by 4 MiB. A stream
// whose audio only starts later joins [media.Demuxer.Streams] when it appears.
// Opening fails with [media.ErrNoAudio] when the program has no audio stream
// or the input ends before its audio, and with [media.ErrUnsupported] when it
// has audio streams, but none the demuxer supports.
//
// A change of sampling rate or channel configuration inside an AAC or MPEG
// audio stream is an error, as in the adts container. Scrambled packets are
// dropped.
package mpegts
