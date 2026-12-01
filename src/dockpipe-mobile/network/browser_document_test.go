package network

import (
	"net/url"
	"strings"
	"testing"
)

func TestMobileBrowserDocumentExposesTextAndExplicitHTTPLinks(t *testing.T) {
	location, err := url.Parse("http://worker.example/docs/index.html")
	if err != nil {
		t.Fatal(err)
	}
	body := []byte(`<!doctype html><head><title>Mobile &amp; remote</title>
<meta http-equiv="refresh" content="0;url=http://local.invalid/"><base href="http://local.invalid/">
<style>hide this style</style></head><body><h1>Bonjour</h1><p>Read <b>this</b>
document.</p><p>Main
  Street<br> Springfield <br><br> MA</p><pre>cd /srv
    ./deploy
    ./verify</pre><table><tr><th>Status</th><th>Checks</th></tr><tr><td>Ready</td><td>3</td></tr></table>
<script>hide this script</script><img src="http://local.invalid/" onload="fetch('http://local.invalid/')">
<dl><dt>Host</dt><dd>example.test</dd></dl><figure><figcaption>Revenue</figcaption></figure><figure><figcaption>Costs</figcaption></figure><span hidden>hide this span</span><a href="../other?a=1&amp;b=2">Reset<br>pass<br hidden><b>word</b></a>
<a href="../account"><div>Account</div><div>settings</div></a>
<a href="file:///local">Local file</a><a href="javascript:alert(1)">Script link</a>
<a href="http://username:password@worker.example/">Embedded credentials</a></body>`)
	page, err := parseMobileBrowserPage(location, "text/html; charset=UTF-8", body)
	if err != nil || page.Title != "Mobile & remote" || page.URL != location.String() ||
		!strings.Contains(page.Text, "Bonjour\n\nRead this document.\n\nMain Street\nSpringfield\n\nMA\n\ncd /srv\n    ./deploy\n    ./verify\n\nStatus Checks\n\nReady 3\n\nHost\n\nexample.test\n\nRevenue\n\nCosts") ||
		strings.Contains(page.Text, "hide this") {
		t.Fatalf("document %+v, error %v", page, err)
	}
	if len(page.Links) != 2 || page.Links[0] != (MobileBrowserLink{URL: "http://worker.example/other?a=1&b=2", Label: "Reset password"}) ||
		page.Links[1] != (MobileBrowserLink{URL: "http://worker.example/account", Label: "Account settings"}) {
		t.Fatalf("links %+v", page.Links)
	}
}

func TestMobileBrowserDocumentIncludesOnlyVisibleDialogs(t *testing.T) {
	location, err := url.Parse("http://worker.example/")
	if err != nil {
		t.Fatal(err)
	}
	body := []byte(`<dialog><p>Closed setup</p><a href="/closed">Continue</a></dialog>
<dialog open="false"><p>Open setup</p><a href="/visible">Visible link</a></dialog>
<dialog open hidden><p>Hidden setup</p><a href="/hidden">Hidden link</a></dialog>`)

	page, err := parseMobileBrowserPage(location, "text/html", body)
	if err != nil || page.Text != "Open setup\n\nVisible link" {
		t.Fatalf("dialog preview = %q, %v", page.Text, err)
	}
	if len(page.Links) != 1 || page.Links[0] != (MobileBrowserLink{URL: "http://worker.example/visible", Label: "Visible link"}) {
		t.Fatalf("unexpected dialog links: %+v", page.Links)
	}
}

func TestMobileBrowserDocumentRejectsUnpreviewableContent(t *testing.T) {
	location, err := url.Parse("http://worker.example/")
	if err != nil {
		t.Fatal(err)
	}
	for _, fixture := range []struct {
		contentType string
		body        []byte
	}{
		{contentType: "application/pdf", body: []byte("mock PDF")},
		{contentType: "text/plain; charset=iso-8859-1", body: []byte("plain text")},
		{contentType: "text/html", body: []byte{0xff}},
	} {
		if _, err := parseMobileBrowserPage(location, fixture.contentType, fixture.body); err == nil {
			t.Fatalf("accepted %s containing %q", fixture.contentType, fixture.body)
		}
	}
}
