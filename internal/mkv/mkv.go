// Package mkv writes a live Matroska video stream of PNG frames.
//
// PNG is lossless, has an encoder in the Go standard library and suits
// dashboards (flat colors, mostly unchanged between frames). The track is
// declared the Video for Windows way, as fourcc MPNG, which FFmpeg and VLC
// (including VLC 3.0, the last release for Windows XP) decode with their
// PNG decoders. The segment has unknown size, so a player can join at any
// frame: every frame is a key frame in its own cluster.
package mkv

import (
	"bytes"
	"encoding/binary"
	"io"
	"time"
)

// Element IDs used here, from the Matroska specification.
const (
	idEBML               = 0x1A45DFA3
	idEBMLVersion        = 0x4286
	idEBMLReadVersion    = 0x42F7
	idEBMLMaxIDLength    = 0x42F2
	idEBMLMaxSizeLength  = 0x42F3
	idDocType            = 0x4282
	idDocTypeVersion     = 0x4287
	idDocTypeReadVersion = 0x4285
	idSegment            = 0x18538067
	idInfo               = 0x1549A966
	idTimecodeScale      = 0x2AD7B1
	idMuxingApp          = 0x4D80
	idWritingApp         = 0x5741
	idTracks             = 0x1654AE6B
	idTrackEntry         = 0xAE
	idTrackNumber        = 0xD7
	idTrackUID           = 0x73C5
	idTrackType          = 0x83
	idFlagLacing         = 0x9C
	idCodecID            = 0x86
	idCodecPrivate       = 0x63A2
	idVideo              = 0xE0
	idPixelWidth         = 0xB0
	idPixelHeight        = 0xBA
	idCluster            = 0x1F43B675
	idTimecode           = 0xE7
	idSimpleBlock        = 0xA3
)

// unknownSize marks an element whose end is the end of the stream.
var unknownSize = []byte{0x01, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF}

func putID(b *bytes.Buffer, id uint32) {
	switch {
	case id >= 1<<24:
		b.Write([]byte{byte(id >> 24), byte(id >> 16), byte(id >> 8), byte(id)})
	case id >= 1<<16:
		b.Write([]byte{byte(id >> 16), byte(id >> 8), byte(id)})
	case id >= 1<<8:
		b.Write([]byte{byte(id >> 8), byte(id)})
	default:
		b.WriteByte(byte(id))
	}
}

// putSize writes an EBML variable-length size in eight bytes.
func putSize(b *bytes.Buffer, n int) {
	var s [8]byte
	binary.BigEndian.PutUint64(s[:], uint64(n))
	s[0] = 0x01
	b.Write(s[:])
}

func elem(b *bytes.Buffer, id uint32, data []byte) {
	putID(b, id)
	putSize(b, len(data))
	b.Write(data)
}

func uintElem(b *bytes.Buffer, id uint32, v uint64) {
	var d [8]byte
	binary.BigEndian.PutUint64(d[:], v)
	i := 0
	for i < 7 && d[i] == 0 {
		i++
	}
	elem(b, id, d[i:])
}

func master(b *bytes.Buffer, id uint32, fill func(*bytes.Buffer)) {
	var inner bytes.Buffer
	fill(&inner)
	elem(b, id, inner.Bytes())
}

// Writer muxes PNG frames into a live Matroska stream.
type Writer struct {
	w     io.Writer
	start time.Time
	last  int64
}

// NewWriter writes the stream header for frames of width × height.
func NewWriter(w io.Writer, width, height int) (*Writer, error) {
	var b bytes.Buffer
	master(&b, idEBML, func(b *bytes.Buffer) {
		uintElem(b, idEBMLVersion, 1)
		uintElem(b, idEBMLReadVersion, 1)
		uintElem(b, idEBMLMaxIDLength, 4)
		uintElem(b, idEBMLMaxSizeLength, 8)
		elem(b, idDocType, []byte("matroska"))
		uintElem(b, idDocTypeVersion, 2)
		uintElem(b, idDocTypeReadVersion, 2)
	})
	putID(&b, idSegment)
	b.Write(unknownSize)
	master(&b, idInfo, func(b *bytes.Buffer) {
		uintElem(b, idTimecodeScale, 1_000_000) // timestamps in milliseconds
		elem(b, idMuxingApp, []byte("anafarg"))
		elem(b, idWritingApp, []byte("anafarg"))
	})
	master(&b, idTracks, func(b *bytes.Buffer) {
		master(b, idTrackEntry, func(b *bytes.Buffer) {
			uintElem(b, idTrackNumber, 1)
			uintElem(b, idTrackUID, 1)
			uintElem(b, idTrackType, 1) // video
			uintElem(b, idFlagLacing, 0)
			elem(b, idCodecID, []byte("V_MS/VFW/FOURCC"))
			elem(b, idCodecPrivate, bitmapInfoHeader(width, height))
			master(b, idVideo, func(b *bytes.Buffer) {
				uintElem(b, idPixelWidth, uint64(width))
				uintElem(b, idPixelHeight, uint64(height))
			})
		})
	})
	if _, err := w.Write(b.Bytes()); err != nil {
		return nil, err
	}
	return &Writer{w: w, start: time.Now(), last: -1}, nil
}

// bitmapInfoHeader is the 40-byte BITMAPINFOHEADER naming the MPNG codec.
func bitmapInfoHeader(width, height int) []byte {
	h := make([]byte, 40)
	binary.LittleEndian.PutUint32(h[0:], 40)
	binary.LittleEndian.PutUint32(h[4:], uint32(width))
	binary.LittleEndian.PutUint32(h[8:], uint32(height))
	binary.LittleEndian.PutUint16(h[12:], 1)  // planes
	binary.LittleEndian.PutUint16(h[14:], 24) // bits per pixel
	copy(h[16:20], "MPNG")
	binary.LittleEndian.PutUint32(h[20:], uint32(width*height*3))
	return h
}

// WriteFrame writes one PNG-encoded frame stamped with the time since the
// stream started. Timestamps always increase, as players require.
func (m *Writer) WriteFrame(png []byte) error {
	ts := time.Since(m.start).Milliseconds()
	if ts <= m.last {
		ts = m.last + 1
	}
	m.last = ts
	var b bytes.Buffer
	master(&b, idCluster, func(b *bytes.Buffer) {
		uintElem(b, idTimecode, uint64(ts))
		block := make([]byte, 0, len(png)+4)
		block = append(block, 0x81, 0, 0, 0x80) // track 1, offset 0, key frame
		block = append(block, png...)
		elem(b, idSimpleBlock, block)
	})
	_, err := m.w.Write(b.Bytes())
	return err
}
