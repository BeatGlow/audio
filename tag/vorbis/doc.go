// Package vorbis reads and writes Vorbis comments.
//
// Vorbis, Opus, Ogg FLAC and native FLAC use them. A comment payload is a vendor
// string followed by NAME=value fields, all little-endian and length-prefixed.
// The functions here turn a payload, or a Vorbis or Opus comment packet, into
// [tag.Metadata] and back. Fields get the "vorbis" namespace and the canonical
// keys of the common field names, and fields with no canonical key stay available
// through [tag.Metadata.SourceTags].
//
// Embedded artwork travels in METADATA_BLOCK_PICTURE fields. Each holds a base64
// encoded FLAC picture block. [Parse] turns the fields that hold a valid picture
// into [tag.Artwork], and [Encode] writes [tag.Artwork] back as such fields.
package vorbis
