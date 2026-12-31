package ingest

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"kanta/internal/midi"
)

// note is one sung syllable: its text, pitch name and length in beats.
type note struct {
	text  string
	pitch string
	beats float64
}

type sample struct {
	title string
	bpm   float64
	lines [][]note
}

func n(text, pitch string, beats float64) note { return note{text, pitch, beats} }

// samples are traditional, public-domain songs used for development.
var samples = []sample{
	{"Twinkle, Twinkle, Little Star", 100, [][]note{
		{n("Twin", "C4", 1), n("kle ", "C4", 1), n("twin", "G4", 1), n("kle ", "G4", 1), n("lit", "A4", 1), n("tle ", "A4", 1), n("star,", "G4", 2)},
		{n("How ", "F4", 1), n("I ", "F4", 1), n("won", "E4", 1), n("der ", "E4", 1), n("what ", "D4", 1), n("you ", "D4", 1), n("are.", "C4", 2)},
		{n("Up ", "G4", 1), n("a", "G4", 1), n("bove ", "F4", 1), n("the ", "F4", 1), n("world ", "E4", 1), n("so ", "E4", 1), n("high,", "D4", 2)},
		{n("Like ", "G4", 1), n("a ", "G4", 1), n("dia", "F4", 1), n("mond ", "F4", 1), n("in ", "E4", 1), n("the ", "E4", 1), n("sky.", "D4", 2)},
		{n("Twin", "C4", 1), n("kle ", "C4", 1), n("twin", "G4", 1), n("kle ", "G4", 1), n("lit", "A4", 1), n("tle ", "A4", 1), n("star,", "G4", 2)},
		{n("How ", "F4", 1), n("I ", "F4", 1), n("won", "E4", 1), n("der ", "E4", 1), n("what ", "D4", 1), n("you ", "D4", 1), n("are.", "C4", 2)},
	}},
	{"Row, Row, Row Your Boat", 90, [][]note{
		{n("Row, ", "C4", 1), n("row, ", "C4", 1), n("row ", "C4", 0.75), n("your ", "D4", 0.25), n("boat,", "E4", 1)},
		{n("Gent", "E4", 0.75), n("ly ", "D4", 0.25), n("down ", "E4", 0.75), n("the ", "F4", 0.25), n("stream.", "G4", 2)},
		{n("Mer", "C5", 1.0/3), n("ri", "C5", 1.0/3), n("ly, ", "C5", 1.0/3), n("mer", "G4", 1.0/3), n("ri", "G4", 1.0/3), n("ly, ", "G4", 1.0/3),
			n("mer", "E4", 1.0/3), n("ri", "E4", 1.0/3), n("ly, ", "E4", 1.0/3), n("mer", "C4", 1.0/3), n("ri", "C4", 1.0/3), n("ly,", "C4", 1.0/3)},
		{n("Life ", "G4", 0.75), n("is ", "F4", 0.25), n("but ", "E4", 0.75), n("a ", "D4", 0.25), n("dream.", "C4", 2)},
	}},
	{"Mary Had a Little Lamb", 110, [][]note{
		{n("Ma", "E4", 1), n("ry ", "D4", 1), n("had ", "C4", 1), n("a ", "D4", 1), n("lit", "E4", 1), n("tle ", "E4", 1), n("lamb,", "E4", 2)},
		{n("lit", "D4", 1), n("tle ", "D4", 1), n("lamb,", "D4", 2), n(" lit", "E4", 1), n("tle ", "G4", 1), n("lamb.", "G4", 2)},
		{n("Ma", "E4", 1), n("ry ", "D4", 1), n("had ", "C4", 1), n("a ", "D4", 1), n("lit", "E4", 1), n("tle ", "E4", 1), n("lamb, ", "E4", 1), n("its", "E4", 1)},
		{n("fleece ", "D4", 1), n("was ", "D4", 1), n("white ", "E4", 1), n("as ", "D4", 1), n("snow.", "C4", 4)},
	}},
	{"Are You Sleeping (Frère Jacques)", 100, [][]note{
		{n("Are ", "C4", 1), n("you ", "D4", 1), n("sleep", "E4", 1), n("ing, ", "C4", 1), n("are ", "C4", 1), n("you ", "D4", 1), n("sleep", "E4", 1), n("ing,", "C4", 1)},
		{n("Bro", "E4", 1), n("ther ", "F4", 1), n("John, ", "G4", 2), n("Bro", "E4", 1), n("ther ", "F4", 1), n("John?", "G4", 2)},
		{n("Morn", "G4", 0.5), n("ing ", "A4", 0.5), n("bells ", "G4", 0.5), n("are ", "F4", 0.5), n("ring", "E4", 1), n("ing, ", "C4", 1),
			n("morn", "G4", 0.5), n("ing ", "A4", 0.5), n("bells ", "G4", 0.5), n("are ", "F4", 0.5), n("ring", "E4", 1), n("ing,", "C4", 1)},
		{n("Ding, ", "C4", 1), n("dang, ", "G3", 1), n("dong. ", "C4", 2), n("Ding, ", "C4", 1), n("dang, ", "G3", 1), n("dong.", "C4", 2)},
	}},
}

var pitchClass = map[byte]int{'C': 0, 'D': 2, 'E': 4, 'F': 5, 'G': 7, 'A': 9, 'B': 11}

func midiKey(p string) byte {
	key := pitchClass[p[0]]
	rest := p[1:]
	if strings.HasPrefix(rest, "#") {
		key++
		rest = rest[1:]
	}
	octave := int(rest[0] - '0')
	return byte(12*(octave+1) + key)
}

// SampleKAR builds a KAR-style karaoke file: melody on a lead instrument,
// a root note bass, and lyrics as text events with "/" and "\" line marks.
func SampleKAR(s sample) []byte {
	const division = 480
	w := midi.NewWriter(division)

	meta := w.Track()
	meta.Meta(0, midi.MetaTrackName, []byte(s.title))
	meta.Tempo(0, s.bpm)
	w.Add(meta)

	words := w.Track()
	words.Meta(0, midi.MetaTrackName, []byte("Words"))
	words.Meta(0, midi.MetaText, []byte("@KMIDI KARAOKE FILE"))
	if s.title != "" { // an untitled sample has no title headers at all, like many real files
		words.Meta(0, midi.MetaText, []byte("@T"+s.title))
		words.Meta(0, midi.MetaText, []byte("@TTraditional"))
	}

	melody := w.Track()
	melody.Meta(0, midi.MetaTrackName, []byte("Melody"))
	melody.Program(0, 0, 73) // flute
	bass := w.Track()
	bass.Meta(0, midi.MetaTrackName, []byte("Bass"))
	bass.Program(0, 1, 32) // acoustic bass

	// One bar of count-in before the first word.
	tick := uint32(4 * division)
	for i, line := range s.lines {
		lineStart := tick
		for j, nt := range line {
			text := nt.text
			if j == 0 && i > 0 {
				if i%2 == 0 {
					text = "\\" + text
				} else {
					text = "/" + text
				}
			}
			words.Meta(tick, midi.MetaText, []byte(text))
			length := uint32(nt.beats * division)
			melody.Note(tick, tick+length*9/10, 0, midiKey(nt.pitch), 96)
			tick += length
		}
		root := midiKey(line[0].pitch) - 24
		bass.Note(lineStart, tick-division/8, 1, root, 70)
	}
	w.Add(words)
	w.Add(melody)
	w.Add(bass)
	return w.Bytes()
}

// Samples writes the sample songs to a temporary folder and imports them.
func (im *Importer) Samples(ctx context.Context) error {
	dir, err := os.MkdirTemp("", "kanta-samples-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	for _, s := range samples {
		name := strings.Map(func(r rune) rune {
			if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
				return r
			}
			return '-'
		}, s.title)
		if err := os.WriteFile(filepath.Join(dir, name+".kar"), SampleKAR(s), 0o644); err != nil {
			return err
		}
	}
	return im.FromDir(ctx, dir)
}

// SampleFile returns one of the sample songs as a karaoke MIDI file, for tests.
func SampleFile(i int) []byte {
	return SampleKAR(samples[i%len(samples)])
}
