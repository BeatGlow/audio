// Package flacmeta writes FLAC metadata blocks.
//
// [Blocks] builds the Vorbis comment block, with the channel layout comments, and
// the picture blocks that follow STREAMINFO. Native FLAC files and Ogg FLAC streams
// share them and differ in two rules, which [Blocks] takes as an option. A native
// file writes a comment block only when it has fields, and has room for pictures
// up to 64 MiB of metadata. An Ogg FLAC stream always writes the comment block and
// keeps every packet within the limits of the Ogg reader.
package flacmeta
