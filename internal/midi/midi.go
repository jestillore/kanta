// Package midi reads the parts of Standard MIDI Files that a karaoke player
// needs: the tempo map, text and lyric meta events, and the song length.
// Note and controller events are skipped; the browser synthesiser plays them.
package midi

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sort"
)

// Meta event types used by karaoke files.
const (
	MetaText      = 0x01
	MetaTrackName = 0x03
	MetaLyric     = 0x05
	MetaEndTrack  = 0x2F
	MetaTempo     = 0x51
)

// defaultTempo is 120 BPM in microseconds per quarter note.
const defaultTempo = 500000

// ErrNotMIDI is returned when the data doesn't start with a MIDI header.
var ErrNotMIDI = errors.New("midi: not a standard MIDI file")

// MetaEvent is a text-like meta event with its absolute position.
type MetaEvent struct {
	Track int
	Tick  uint32
	Type  byte
	Data  []byte
}

type tempoChange struct {
	tick  uint32
	usPQN uint32
}

// File is the parsed subset of a Standard MIDI File.
type File struct {
	Format    uint16
	Tracks    int
	Division  uint16
	Meta      []MetaEvent
	tempos    []tempoChange
	lastTick  uint32
	smpteRate float64
}

// Parse reads a Standard MIDI File. Unknown chunks are skipped; a truncated
// track keeps the events read before the damage, as players do.
func Parse(data []byte) (*File, error) {
	r := bytes.NewReader(data)
	id, body, err := readChunk(r)
	if err != nil || id != "MThd" || len(body) < 6 {
		return nil, ErrNotMIDI
	}

	f := &File{
		Format:   binary.BigEndian.Uint16(body[0:2]),
		Division: binary.BigEndian.Uint16(body[4:6]),
	}
	if f.Division&0x8000 != 0 {
		// SMPTE timing: -frames per second in the high byte, ticks per frame in the low byte.
		fps := float64(256 - int(f.Division>>8))
		if fps == 29 {
			fps = 29.97
		}
		f.smpteRate = fps * float64(f.Division&0xFF)
	} else if f.Division == 0 {
		return nil, fmt.Errorf("midi: division is zero")
	}

	for r.Len() > 0 {
		id, body, err := readChunk(r)
		if err != nil {
			if f.Tracks == 0 {
				return nil, fmt.Errorf("midi: reading chunk: %w", err)
			}
			break
		}
		if id != "MTrk" {
			continue
		}
		f.parseTrack(f.Tracks, body)
		f.Tracks++
	}
	if f.Tracks == 0 {
		return nil, fmt.Errorf("midi: no tracks")
	}

	sort.SliceStable(f.tempos, func(i, j int) bool { return f.tempos[i].tick < f.tempos[j].tick })
	sort.SliceStable(f.Meta, func(i, j int) bool { return f.Meta[i].Tick < f.Meta[j].Tick })
	return f, nil
}

func readChunk(r *bytes.Reader) (string, []byte, error) {
	var hdr [8]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return "", nil, err
	}
	n := binary.BigEndian.Uint32(hdr[4:8])
	if int64(n) > int64(r.Len()) {
		// Truncated chunk: hand back what is there.
		n = uint32(r.Len())
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(r, body); err != nil {
		return "", nil, err
	}
	return string(hdr[0:4]), body, nil
}

func (f *File) parseTrack(track int, b []byte) {
	var tick uint32
	var status byte
	i := 0
	for i < len(b) {
		delta, n := readVarLen(b[i:])
		if n == 0 {
			return
		}
		i += n
		tick += delta
		if tick > f.lastTick {
			f.lastTick = tick
		}
		if i >= len(b) {
			return
		}

		c := b[i]
		switch {
		case c == 0xFF:
			if i+2 > len(b) {
				return
			}
			typ := b[i+1]
			length, n := readVarLen(b[i+2:])
			if n == 0 {
				return
			}
			start := i + 2 + n
			end := start + int(length)
			if end > len(b) {
				return
			}
			data := b[start:end]
			i = end
			switch typ {
			case MetaTempo:
				if len(data) == 3 {
					us := uint32(data[0])<<16 | uint32(data[1])<<8 | uint32(data[2])
					if us > 0 {
						f.tempos = append(f.tempos, tempoChange{tick: tick, usPQN: us})
					}
				}
			case MetaEndTrack:
				return
			case MetaText, MetaTrackName, MetaLyric:
				f.Meta = append(f.Meta, MetaEvent{Track: track, Tick: tick, Type: typ, Data: append([]byte(nil), data...)})
			}
			status = 0
		case c == 0xF0 || c == 0xF7:
			length, n := readVarLen(b[i+1:])
			if n == 0 {
				return
			}
			i += 1 + n + int(length)
			status = 0
		default:
			if c&0x80 != 0 {
				status = c
				i++
			} else if status == 0 {
				// Data byte without a running status: the track is corrupt.
				return
			}
			i += dataBytes(status)
		}
	}
}

func dataBytes(status byte) int {
	switch status & 0xF0 {
	case 0xC0, 0xD0:
		return 1
	case 0x80, 0x90, 0xA0, 0xB0, 0xE0:
		return 2
	}
	return 0
}

func readVarLen(b []byte) (uint32, int) {
	var v uint32
	for i := 0; i < len(b) && i < 4; i++ {
		v = v<<7 | uint32(b[i]&0x7F)
		if b[i]&0x80 == 0 {
			return v, i + 1
		}
	}
	return 0, 0
}

// TickToMs converts an absolute tick to milliseconds using the tempo map.
func (f *File) TickToMs(tick uint32) int64 {
	if f.smpteRate > 0 {
		return int64(float64(tick) / f.smpteRate * 1000)
	}
	var us float64
	var prevTick uint32
	tempo := uint32(defaultTempo)
	for _, t := range f.tempos {
		if t.tick >= tick {
			break
		}
		us += float64(t.tick-prevTick) * float64(tempo) / float64(f.Division)
		prevTick = t.tick
		tempo = t.usPQN
	}
	us += float64(tick-prevTick) * float64(tempo) / float64(f.Division)
	return int64(us / 1000)
}

// DurationMs is the time of the last event in the file.
func (f *File) DurationMs() int64 {
	return f.TickToMs(f.lastTick)
}
