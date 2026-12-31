package midi

import (
	"strings"
	"testing"
)

// karFile builds a KAR-style file: lyrics as FF 01 text events on track 1.
func karFile(t *testing.T, bpm float64, texts []string) []byte {
	t.Helper()
	w := NewWriter(480)
	tr0 := w.Track()
	tr0.Meta(0, MetaTrackName, []byte("Track Zero Name"))
	tr0.Tempo(0, bpm)
	w.Add(tr0)

	words := w.Track()
	words.Meta(0, MetaText, []byte("@KMIDI KARAOKE FILE"))
	words.Meta(0, MetaText, []byte("@TMy Song"))
	words.Meta(0, MetaText, []byte("@TSome Artist"))
	for i, s := range texts {
		words.Meta(uint32(i)*480, MetaText, []byte(s))
	}
	w.Add(words)
	return w.Bytes()
}

func lineTexts(l *Lyrics) []string {
	var out []string
	for _, line := range l.Lines {
		var b strings.Builder
		if line.Verse {
			b.WriteString("¶")
		}
		for _, s := range line.Syllables {
			b.WriteString(s.Text)
		}
		out = append(out, b.String())
	}
	return out
}

func TestParseRejectsNonMIDI(t *testing.T) {
	for _, data := range [][]byte{nil, []byte("hello world"), []byte("MThd")} {
		if _, err := Parse(data); err == nil {
			t.Errorf("Parse(%q) returned no error", data)
		}
	}
}

func TestTickToMsFollowsTempoChanges(t *testing.T) {
	w := NewWriter(480)
	tr := w.Track()
	tr.Tempo(0, 120)  // 500 ms per beat
	tr.Tempo(960, 60) // after 2 beats (1000 ms), 1000 ms per beat
	tr.Note(960, 1440, 0, 60, 100)
	w.Add(tr)

	f, err := Parse(w.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		tick uint32
		want int64
	}{
		{0, 0},
		{480, 500},
		{960, 1000},
		{1440, 2000},
	}
	for _, tt := range tests {
		if got := f.TickToMs(tt.tick); got != tt.want {
			t.Errorf("TickToMs(%d) = %d, want %d", tt.tick, got, tt.want)
		}
	}
	if got := f.DurationMs(); got != 2000 {
		t.Errorf("DurationMs() = %d, want 2000", got)
	}
}

func TestParseHandlesRunningStatus(t *testing.T) {
	// Note-on, then a second note-on using running status, then a lyric.
	track := []byte{
		0x00, 0x90, 0x3C, 0x40,
		0x60, 0x3E, 0x40, // running status
		0x00, 0xFF, 0x05, 0x02, 'h', 'i',
		0x00, 0xFF, 0x2F, 0x00,
	}
	data := append([]byte("MThd\x00\x00\x00\x06\x00\x00\x00\x01\x01\xE0MTrk\x00\x00\x00"), byte(len(track)))
	data = append(data, track...)

	f, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Meta) != 1 || string(f.Meta[0].Data) != "hi" || f.Meta[0].Tick != 0x60 {
		t.Fatalf("Meta = %+v, want one lyric \"hi\" at tick 96", f.Meta)
	}
}

func TestExtractLyricsKAR(t *testing.T) {
	data := karFile(t, 120, []string{
		"\\Twin", "kle ", "twin", "kle ", "lit", "tle ", "star",
		"/How ", "I ", "won", "der",
		"\\Up ", "a", "bove",
	})
	f, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	l, ok := ExtractLyrics(f)
	if !ok {
		t.Fatal("ExtractLyrics found no lyrics")
	}
	if l.Source != "kar" || l.Title != "My Song" || l.Artist != "Some Artist" {
		t.Errorf("got source=%q title=%q artist=%q", l.Source, l.Title, l.Artist)
	}
	want := []string{"Twinkle twinkle little star", "How I wonder", "¶Up above"}
	if got := lineTexts(l); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("lines = %q, want %q", got, want)
	}
	if first := l.Lines[1].Syllables[0]; first.TimeMs != 3500 {
		t.Errorf("\"How\" at %d ms, want 3500", first.TimeMs)
	}
}

func TestExtractLyricsPrefersLyricEventsAndBusiestTrack(t *testing.T) {
	w := NewWriter(96)
	tr0 := w.Track()
	tr0.Meta(0, MetaTrackName, []byte("Real Title"))
	tr0.Meta(0, MetaLyric, []byte("stray"))
	w.Add(tr0)

	vocals := w.Track()
	texts := []string{"One ", "two ", "three\r", "four ", "five ", "six\n", "se", "ven ", "eight"}
	for i, s := range texts {
		vocals.Meta(uint32(i)*96, MetaLyric, []byte(s))
	}
	w.Add(vocals)

	// Text events too, which must be ignored because lyric events exist.
	other := w.Track()
	for i := range 10 {
		other.Meta(uint32(i)*96, MetaText, []byte("ignored "))
	}
	w.Add(other)

	f, err := Parse(w.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	l, ok := ExtractLyrics(f)
	if !ok {
		t.Fatal("ExtractLyrics found no lyrics")
	}
	want := []string{"One two three", "four five six", "seven eight"}
	if got := lineTexts(l); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("lines = %q, want %q", got, want)
	}
	if l.Source != "lyric" || l.Title != "Real Title" {
		t.Errorf("source=%q title=%q", l.Source, l.Title)
	}
}

func TestExtractLyricsSplitsLongLinesAndPauses(t *testing.T) {
	w := NewWriter(480)
	tr := w.Track()
	tr.Tempo(0, 120)
	tick := uint32(0)
	// 12 words without any line marks, then a 6 second pause.
	for range 12 {
		tr.Meta(tick, MetaLyric, []byte("word "))
		tick += 240
	}
	tick += 480 * 12
	tr.Meta(tick, MetaLyric, []byte("after"))
	w.Add(tr)

	f, err := Parse(w.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	l, ok := ExtractLyrics(f)
	if !ok {
		t.Fatal("no lyrics")
	}
	for _, line := range lineTexts(l) {
		if len([]rune(line)) > maxLineChars {
			t.Errorf("line %q is longer than %d", line, maxLineChars)
		}
	}
	last := l.Lines[len(l.Lines)-1]
	if len(last.Syllables) != 1 || last.Syllables[0].Text != "after" {
		t.Errorf("pause didn't start a new line: last line = %+v", last)
	}
}

func TestExtractLyricsNoneInPlainMIDI(t *testing.T) {
	w := NewWriter(480)
	tr := w.Track()
	tr.Meta(0, MetaText, []byte("copyright notice"))
	tr.Note(0, 480, 0, 60, 100)
	w.Add(tr)

	f, err := Parse(w.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if l, ok := ExtractLyrics(f); ok {
		t.Errorf("found lyrics in a plain MIDI: %+v", l)
	}
}

func TestDecodeTextLatin1(t *testing.T) {
	if got := decodeText([]byte{'c', 'a', 'f', 0xE9}); got != "café" {
		t.Errorf("decodeText = %q, want café", got)
	}
	if got := decodeText([]byte("café")); got != "café" {
		t.Errorf("decodeText(utf8) = %q", got)
	}
}
