package clipops

import "testing"

func TestRichHTMLLooksTabular(t *testing.T) {
	if !RichHTMLLooksTabular("<table><tr><td>x</td></tr></table>") {
		t.Error("table not tabular")
	}
	if RichHTMLLooksTabular("<p>plain</p>") {
		t.Error("paragraph called tabular")
	}
	if RichHTMLLooksTabular("") {
		t.Error("empty called tabular")
	}
}

func TestSpreadsheetSource(t *testing.T) {
	hits := []string{"excel.exe", `C:\Program Files\Microsoft Office\root\Office16\EXCEL.EXE`, "wps", "wpssheet", "soffice.exe", "Microsoft Excel", "spreadsheet"}
	for _, s := range hits {
		if !IsSpreadsheetLikeSource(s) {
			t.Errorf("spreadsheet miss: %q", s)
		}
	}
	misses := []string{"notepad.exe", "chrome", "", "Word"}
	for _, s := range misses {
		if IsSpreadsheetLikeSource(s) {
			t.Errorf("spreadsheet false hit: %q", s)
		}
	}
}

func TestIsAnimatedGifSrc(t *testing.T) {
	if !IsAnimatedGifSrc("data:image/gif;base64,R0lGOD") {
		t.Error("data gif miss")
	}
	if !IsAnimatedGifSrc("/tmp/x.gif") {
		t.Error("gif path miss")
	}
	if !IsAnimatedGifSrc("/tmp/x.gif#frag") {
		t.Error("gif with fragment miss")
	}
	if IsAnimatedGifSrc("/tmp/x.png") {
		t.Error("png called gif")
	}
	if IsAnimatedGifSrc("") {
		t.Error("empty called gif")
	}
}

func TestPreferRichImageFallback(t *testing.T) {
	cases := []struct {
		name string
		in   RichDisplayInput
		want bool
	}{
		{"gif always", RichDisplayInput{ImageSrc: "x.gif", Text: "has text", HTML: "<p>x</p>"}, true},
		{"no text", RichDisplayInput{Text: "  ", HTML: "<p>x</p>"}, true},
		{"tabular spreadsheet", RichDisplayInput{Text: "1\t2", HTML: "<table><tr><td>1</td></tr></table>", SourceApp: "excel.exe"}, true},
		{"tabular notepad", RichDisplayInput{Text: "1", HTML: "<table><tr><td>1</td></tr></table>", SourceApp: "notepad.exe"}, false},
		{"plain text", RichDisplayInput{Text: "hello", HTML: "<p>hello</p>", SourceApp: "notepad.exe"}, false},
	}
	for _, c := range cases {
		if got := PreferRichImageFallback(c.in); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}

func TestRichDisplayDecision(t *testing.T) {
	if RichDisplay("1", "<table><tr><td>1</td></tr></table>", "excel.exe", "", "") != RichDisplayImage {
		t.Error("spreadsheet table should display as image")
	}
	if RichDisplay("hello", "<p>hello</p>", "notepad.exe", "", "") != RichDisplayText {
		t.Error("plain rich text should display as text")
	}
}
