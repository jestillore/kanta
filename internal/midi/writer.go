package midi

import (
	"bytes"
	"encoding/binary"
)

// Writer builds simple format-1 MIDI files. It is used for sample songs and
// test fixtures, not for round-tripping real files.
type Writer struct {
	Division uint16
	tracks   [][]byte
}

// TrackBuilder appends events to one track; positions are absolute ticks and
// must be added in order.
type TrackBuilder struct {
	buf      bytes.Buffer
	lastTick uint32
}

// NewWriter creates a writer with the given ticks per quarter note.
func NewWriter(division uint16) *Writer {
	return &Writer{Division: division}
}

// Track starts a new track.
func (w *Writer) Track() *TrackBuilder {
	return &TrackBuilder{}
}

// Add finishes a track and adds it to the file.
func (w *Writer) Add(t *TrackBuilder) {
	t.Meta(t.lastTick, MetaEndTrack, nil)
	w.tracks = append(w.tracks, t.buf.Bytes())
}

// Bytes returns the encoded file.
func (w *Writer) Bytes() []byte {
	var out bytes.Buffer
	out.WriteString("MThd")
	_ = binary.Write(&out, binary.BigEndian, uint32(6))
	_ = binary.Write(&out, binary.BigEndian, uint16(1))
	_ = binary.Write(&out, binary.BigEndian, uint16(len(w.tracks)))
	_ = binary.Write(&out, binary.BigEndian, w.Division)
	for _, t := range w.tracks {
		out.WriteString("MTrk")
		_ = binary.Write(&out, binary.BigEndian, uint32(len(t)))
		out.Write(t)
	}
	return out.Bytes()
}

func (t *TrackBuilder) delta(tick uint32) {
	if tick < t.lastTick {
		tick = t.lastTick
	}
	t.buf.Write(varLen(tick - t.lastTick))
	t.lastTick = tick
}

// Meta adds a meta event.
func (t *TrackBuilder) Meta(tick uint32, typ byte, data []byte) {
	t.delta(tick)
	t.buf.WriteByte(0xFF)
	t.buf.WriteByte(typ)
	t.buf.Write(varLen(uint32(len(data))))
	t.buf.Write(data)
}

// Tempo adds a tempo change in beats per minute.
func (t *TrackBuilder) Tempo(tick uint32, bpm float64) {
	us := uint32(60000000 / bpm)
	t.Meta(tick, MetaTempo, []byte{byte(us >> 16), byte(us >> 8), byte(us)})
}

// Program sets the instrument of a channel.
func (t *TrackBuilder) Program(tick uint32, channel, program byte) {
	t.delta(tick)
	t.buf.Write([]byte{0xC0 | channel&0x0F, program & 0x7F})
}

// Note adds a note-on at start and a note-off at end. Notes on one track must
// not overlap, because events are written in order.
func (t *TrackBuilder) Note(start, end uint32, channel, key, velocity byte) {
	t.delta(start)
	t.buf.Write([]byte{0x90 | channel&0x0F, key & 0x7F, velocity & 0x7F})
	t.delta(end)
	t.buf.Write([]byte{0x80 | channel&0x0F, key & 0x7F, 0})
}

func varLen(v uint32) []byte {
	out := []byte{byte(v & 0x7F)}
	for v >>= 7; v > 0; v >>= 7 {
		out = append([]byte{byte(v&0x7F) | 0x80}, out...)
	}
	return out
}
