package midi

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// Syllable is one timed piece of lyric text. Text keeps its spaces so the
// player can join syllables back into words.
type Syllable struct {
	TimeMs int64  `json:"t"`
	Text   string `json:"text"`
}

// Line is one displayed lyric line. Verse marks the first line of a new verse.
type Line struct {
	Verse     bool       `json:"verse,omitempty"`
	Syllables []Syllable `json:"s"`
}

// Lyrics is the timed lyric sheet of a song.
type Lyrics struct {
	Title      string `json:"title,omitempty"`
	Artist     string `json:"artist,omitempty"`
	Source     string `json:"source"` // "lyric" (FF 05 events) or "kar" (FF 01 text events)
	DurationMs int64  `json:"durationMs"`
	Lines      []Line `json:"lines"`
}

const (
	// minEvents is how many timed events a track needs to count as lyrics.
	minEvents = 8
	// lineGapMs starts a new line when the singer pauses this long.
	lineGapMs = 4000
	// maxLineChars splits lines from files that never mark line breaks.
	maxLineChars = 48
)

// ExtractLyrics returns the timed lyrics of a karaoke MIDI, or false when the
// file has none. Lyric meta events (FF 05) win over KAR text events (FF 01);
// within a type the track with the most events is used, because some files
// carry the same lyrics on several tracks.
func ExtractLyrics(f *File) (*Lyrics, bool) {
	lyricTrack, lyricCount := busiestTrack(f, MetaLyric, false)
	textTrack, textCount := busiestTrack(f, MetaText, true)

	l := &Lyrics{DurationMs: f.DurationMs()}
	var events []MetaEvent
	switch {
	case lyricCount >= minEvents:
		l.Source = "lyric"
		events = trackEvents(f, MetaLyric, lyricTrack, false)
	case textCount >= minEvents:
		l.Source = "kar"
		events = trackEvents(f, MetaText, textTrack, true)
	default:
		return nil, false
	}

	decode := textDecoder(titleAndLyricTexts(f, events))
	readKARHeaders(f, l, decode)
	l.Lines = buildLines(f, events, decode)
	if len(l.Lines) == 0 {
		return nil, false
	}
	if l.Title == "" {
		l.Title = trackName(f, decode)
	}
	return l, true
}

// titleAndLyricTexts returns the raw texts ExtractLyrics decodes: the KAR
// headers, the first track's name and the lyric events.
func titleAndLyricTexts(f *File, events []MetaEvent) [][]byte {
	var texts [][]byte
	for _, e := range f.Meta {
		switch {
		case e.Type == MetaText && isKARHeader(e.Data):
			texts = append(texts, beforeNUL(e.Data))
		case e.Type == MetaTrackName && e.Track == 0:
			texts = append(texts, beforeNUL(e.Data))
		}
	}
	for _, e := range events {
		texts = append(texts, e.Data)
	}
	return texts
}

func busiestTrack(f *File, typ byte, skipHeaders bool) (int, int) {
	counts := map[int]int{}
	for _, e := range f.Meta {
		if e.Type == typ && !(skipHeaders && isKARHeader(e.Data)) {
			counts[e.Track]++
		}
	}
	best, bestCount := -1, 0
	for track, n := range counts {
		if n > bestCount || (n == bestCount && track < best) {
			best, bestCount = track, n
		}
	}
	return best, bestCount
}

func trackEvents(f *File, typ byte, track int, skipHeaders bool) []MetaEvent {
	var out []MetaEvent
	for _, e := range f.Meta {
		if e.Type == typ && e.Track == track && !(skipHeaders && isKARHeader(e.Data)) {
			out = append(out, e)
		}
	}
	return out
}

func isKARHeader(b []byte) bool {
	return len(b) > 0 && b[0] == '@'
}

// readKARHeaders reads "@T" lines: the first is the title, the second
// usually the artist.
func readKARHeaders(f *File, l *Lyrics, decode decoder) {
	var titles []string
	for _, e := range f.Meta {
		if e.Type != MetaText || len(e.Data) < 2 || e.Data[0] != '@' || e.Data[1] != 'T' {
			continue
		}
		if s := titleText(e.Data[2:], decode); s != "" {
			titles = append(titles, s)
		}
	}
	if len(titles) > 0 {
		l.Title = titles[0]
	}
	if len(titles) > 1 {
		l.Artist = titles[1]
	}
}

func trackName(f *File, decode decoder) string {
	for _, e := range f.Meta {
		if e.Type == MetaTrackName && e.Track == 0 {
			return titleText(e.Data, decode)
		}
	}
	return ""
}

type lineBuilder struct {
	lines   []Line
	cur     Line
	chars   int
	pending bool // a verse break was requested before the next line
}

func (b *lineBuilder) breakLine(verse bool) {
	if len(b.cur.Syllables) > 0 {
		b.lines = append(b.lines, b.cur)
		b.cur = Line{}
		b.chars = 0
	}
	if verse && len(b.lines) > 0 {
		b.pending = true
	}
}

func (b *lineBuilder) add(s Syllable) {
	if len(b.cur.Syllables) == 0 {
		b.cur.Verse = b.pending
		b.pending = false
		// A line never starts with the space that separated it from the last word.
		s.Text = strings.TrimLeft(s.Text, " ")
		if s.Text == "" {
			return
		}
	}
	if lastEndsWithSpace(b) {
		// One space between words, even when both syllables bring one.
		s.Text = strings.TrimLeft(s.Text, " ")
		if s.Text == "" {
			return
		}
	}
	b.cur.Syllables = append(b.cur.Syllables, s)
	b.chars += utf8.RuneCountInString(s.Text)
}

// underscores matches "_" and the spaces around it: some files write "_"
// where the words have a space, alone, next to a space, or in long runs.
var underscores = regexp.MustCompile(`[ _]*_[ _]*`)

// cleanLyric drops NUL padding and turns underscores into one space.
func cleanLyric(s string) string {
	return underscores.ReplaceAllString(strings.ReplaceAll(s, "\x00", ""), " ")
}

func buildLines(f *File, events []MetaEvent, decode decoder) []Line {
	b := &lineBuilder{}
	var lastMs int64 = -1
	for _, e := range events {
		text := cleanLyric(decode(e.Data))
		ms := f.TickToMs(e.Tick)

		// Leading markers: "\" starts a verse, "/" or a newline starts a line.
		for len(text) > 0 {
			switch text[0] {
			case '\\':
				b.breakLine(true)
			case '/', '\r', '\n':
				b.breakLine(false)
			default:
				goto body
			}
			text = text[1:]
		}
	body:
		// Trailing newlines end the line after this syllable.
		trimmed := strings.TrimRight(text, "\r\n")
		breakAfter := len(trimmed) != len(text)
		text = trimmed

		if text != "" {
			wordStart := strings.HasPrefix(text, " ") || lastEndsWithSpace(b)
			if len(b.cur.Syllables) > 0 && lastMs >= 0 && ms-lastMs >= lineGapMs {
				b.breakLine(false)
			} else if wordStart && b.chars+utf8.RuneCountInString(text) > maxLineChars {
				b.breakLine(false)
			}
			b.add(Syllable{TimeMs: ms, Text: text})
			lastMs = ms
		}
		if breakAfter {
			b.breakLine(false)
		}
	}
	b.breakLine(false)
	return b.lines
}

func lastEndsWithSpace(b *lineBuilder) bool {
	n := len(b.cur.Syllables)
	return n > 0 && strings.HasSuffix(b.cur.Syllables[n-1].Text, " ")
}
