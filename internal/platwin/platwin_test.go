package platwin

import (
	"testing"
	"unicode/utf16"
)

func TestFakeRecordsPaste(t *testing.T) {
	f := NewFake()
	if err := f.Paste(true); err != nil {
		t.Fatal(err)
	}
	if err := f.Paste(false); err != nil {
		t.Fatal(err)
	}
	if len(f.PasteCalls) != 2 || f.PasteCalls[0] != true || f.PasteCalls[1] != false {
		t.Fatalf("PasteCalls = %v", f.PasteCalls)
	}
}

func TestFakeRecordsMoveTo(t *testing.T) {
	f := NewFake()
	f.MoveTo(42, 10, 20)
	if len(f.MoveCalls) != 1 || f.MoveCalls[0] != (MoveCall{HWND: 42, X: 10, Y: 20}) {
		t.Fatalf("MoveCalls = %v", f.MoveCalls)
	}
}

func TestFakeSourceAndHTML(t *testing.T) {
	f := NewFake()
	f.SourceName = "notepad.exe"
	f.SourcePath = `C:\Windows\notepad.exe`
	f.SourceOK = true
	f.HTMLValue = "<b>x</b>"
	f.HTMLOK = true
	name, path, ok := f.Source()
	if !ok || name != "notepad.exe" || path != `C:\Windows\notepad.exe` {
		t.Fatalf("Source = %q %q %v", name, path, ok)
	}
	html, ok := f.ReadHTML()
	if !ok || html != "<b>x</b>" {
		t.Fatalf("ReadHTML = %q %v", html, ok)
	}
}

func TestCurrentOnThisPlatform(t *testing.T) {
	p := Current()
	if p.Foreground == nil || p.Paste == nil || p.Mover == nil || p.HTML == nil {
		t.Fatalf("Current() left a gap nil: %+v", p)
	}
}

func TestParseCFHTMLFragment(t *testing.T) {
	block := "Version:0.9\r\nStartHTML:0000000106\r\nEndHTML:0000000190\r\n" +
		"StartFragment:0000000132\r\nEndFragment:0000000176\r\n" +
		"<html><body><!--StartFragment--><b>frag</b><!--EndFragment--></body></html>"
	got, ok := ParseCFHTML([]byte(block))
	if !ok {
		t.Fatal("ParseCFHTML ok = false")
	}
	if got != "<b>frag</b>" {
		t.Fatalf("fragment = %q, want <b>frag</b>", got)
	}
	// Missing fragment markers: the whole HTML between StartHTML/EndHTML.
	block2 := "Version:0.9\r\nStartHTML:0000000056\r\nEndHTML:0000000140\r\nStartFragment:0000000000\r\nEndFragment:0000000000\r\n<html>body</html>"
	got2, ok2 := ParseCFHTML([]byte(block2))
	if !ok2 || got2 != "<html>body</html>" {
		t.Fatalf("no-fragment parse = %q %v", got2, ok2)
	}
	// Empty block.
	if _, ok := ParseCFHTML(nil); ok {
		t.Fatal("empty block parsed")
	}
}

func TestParseCFHTMLUTF16(t *testing.T) {
	// UTF-16LE block with BOM: offsets count encoded bytes.
	body := "<!--StartFragment--><b>你</b><!--EndFragment-->"
	header := "Version:0.9\r\nStartHTML:0000000106\r\nEndHTML:0000000000\r\nStartFragment:0000000000\r\nEndFragment:0000000000\r\n"
	encoded := append(append([]byte{0xFF, 0xFE}, utf16LE(header)...), utf16LE(body)...)
	got, ok := ParseCFHTML(encoded)
	if !ok {
		t.Fatal("utf16 block did not parse")
	}
	if got != "<b>你</b>" {
		t.Fatalf("utf16 fragment = %q", got)
	}
}

func TestParseCFHTMLRepairsMissingBracket(t *testing.T) {
	block := "Version:0.9\r\nStartHTML:0000000000\r\nEndHTML:0000000000\r\n" +
		"StartFragment:0000000000\r\nEndFragment:0000000000\r\n" +
		"<!--StartFragment-->table border=0><tr><td>A</td></tr><!--EndFragment-->"
	got, ok := ParseCFHTML([]byte(block))
	if !ok || got != "<table border=0><tr><td>A</td></tr>" {
		t.Fatalf("repair = %q %v", got, ok)
	}
}

func utf16LE(s string) []byte {
	out := make([]byte, 0, len(s)*2)
	for _, r := range s {
		if r > 0xFFFF {
			r1, r2 := utf16.EncodeRune(r)
			out = append(out, byte(r1), byte(r1>>8), byte(r2), byte(r2>>8))
			continue
		}
		out = append(out, byte(r), byte(r>>8))
	}
	return out
}
