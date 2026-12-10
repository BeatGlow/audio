package m4a

import "encoding/binary"

// streamInfoSize is the size of the FLAC STREAMINFO metadata block body.
const streamInfoSize = 34

// TimeRun is a run of packets of one duration, in ticks of the media time
// scale.
type TimeRun struct{ Count, Delta uint32 }

// FLACDescription describes encoded FLAC frames. Each packet is one frame,
// and Runs gives their durations in order, in ticks of Rate.
type FLACDescription struct {
	Rate       uint32
	Channels   uint16
	Depth      uint16
	StreamInfo []byte // The 34-byte STREAMINFO body.
	Runs       []TimeRun
}

// FinishFLAC appends the fLaC sample description and timing tables. The
// sample entry holds a dfLa box with STREAMINFO as its only metadata block,
// as in the FLAC in ISO base media mapping of Xiph.
func (w *Writer) FinishFLAC(desc FLACDescription, userData []byte) error {
	if desc.Rate == 0 || desc.Channels == 0 || len(desc.StreamInfo) != streamInfoSize {
		return errLayout
	}
	var packets uint64
	for _, r := range desc.Runs {
		packets += uint64(r.Count)
		if r.Count == 0 || r.Delta == 0 {
			return errLayout
		}
	}
	if packets != uint64(w.packets) {
		return errLayout
	}
	// Version 0 and no flags, then the last metadata block: STREAMINFO.
	dfLa := binary.BigEndian.AppendUint32(nil, 0)
	dfLa = append(dfLa, 0x80, 0, 0, streamInfoSize)
	dfLa = append(dfLa, desc.StreamInfo...)
	return w.finish(trackDescription{
		AudioDescription: AudioDescription{Rate: desc.Rate, Channels: desc.Channels, Depth: desc.Depth},
		dfLa:             dfLa,
		runs:             desc.Runs,
	}, userData)
}
