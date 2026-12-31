package midi

import (
	"bytes"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
)

// decoder turns a file's text bytes into UTF-8.
type decoder func([]byte) string

// textDecoder picks how a file's text is encoded, from the texts it will
// decode: the title and the lyrics, not other text events, which can hold
// bytes of no encoding at all. Text that is valid UTF-8 is always read as
// such. For the rest, one encoding is chosen for all of it together: a single
// byte like E9 is "é" in Windows-1252 and "й" in Windows-1251, so one
// syllable can't tell.
//
//   - Shift-JIS when it has kana or Japanese punctuation, well more than
//     bytes that don't decode (titles are often cut off mid-character).
//     Kanji and full-width letters don't count: Cyrillic bytes decode as
//     kanji, and a DOS-era "é" (0x82) before a letter as a full-width letter.
//   - Windows-1251 when letters above 0xC0 outnumber ASCII letters and many
//     of them come in runs, as Cyrillic words do. Vietnamese (VNI) also has
//     many such bytes, but each follows an ASCII letter.
//   - Windows-1252 otherwise, the usual encoding of Western karaoke files.
func textDecoder(texts [][]byte) decoder {
	var legacy []byte
	for _, t := range texts {
		if !utf8.Valid(t) {
			legacy = append(legacy, t...)
			legacy = append(legacy, '\n')
		}
	}
	var enc encoding.Encoding = charmap.Windows1252
	switch {
	case len(legacy) == 0:
	case looksJapanese(legacy):
		enc = japanese.ShiftJIS
	case looksCyrillic(legacy):
		enc = charmap.Windows1251
	}
	return func(b []byte) string {
		if utf8.Valid(b) {
			return string(b)
		}
		out, err := enc.NewDecoder().Bytes(b)
		if err != nil {
			return strings.ToValidUTF8(string(b), "\uFFFD")
		}
		return string(out)
	}
}

func looksJapanese(b []byte) bool {
	out, err := japanese.ShiftJIS.NewDecoder().Bytes(b)
	if err != nil {
		return false
	}
	var kana, broken int
	for _, r := range string(out) {
		switch {
		case r == utf8.RuneError:
			broken++
		case isJapaneseMark(r):
			kana++
		}
	}
	return kana > 0 && broken*4 <= kana
}

// isJapaneseMark reports CJK punctuation, kana, and full-width punctuation
// (not full-width letters or digits).
func isJapaneseMark(r rune) bool {
	switch {
	case r >= 0x3000 && r <= 0x30FF:
		return true
	case r >= 0xFF01 && r <= 0xFF5E:
		return !(r >= 0xFF10 && r <= 0xFF19) && !(r >= 0xFF21 && r <= 0xFF3A) && !(r >= 0xFF41 && r <= 0xFF5A)
	}
	return false
}

func looksCyrillic(b []byte) bool {
	var high, ascii, inRuns, run int
	endRun := func() {
		if run >= 3 {
			inRuns += run
		}
		run = 0
	}
	for _, c := range b {
		if c >= 0xC0 {
			high++
			run++
			continue
		}
		endRun()
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
			ascii++
		}
	}
	endRun()
	return high > ascii && inRuns*4 >= high
}

// titleText decodes a title: cut at the NUL that ends a fixed-size C string,
// without a last character that was cut in half.
func titleText(b []byte, decode decoder) string {
	return strings.TrimSpace(strings.TrimRight(decode(beforeNUL(b)), "\uFFFD"))
}

// beforeNUL cuts text stored as a fixed-size C string at its terminator.
func beforeNUL(b []byte) []byte {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		return b[:i]
	}
	return b
}
