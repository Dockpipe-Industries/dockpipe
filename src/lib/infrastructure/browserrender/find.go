package browserrender

import (
	"context"
	"unicode/utf8"

	"dockpipe/src/lib/domain/browser"
)

type browserTextFinder interface {
	FindText(context.Context, browser.FindOptions) (browser.FindResult, error)
}

func renderFindText(ctx context.Context, engine Engine, options *browser.FindOptions) View {
	if options == nil || options.Text == "" || len(options.Text) > 512 || !utf8.ValidString(options.Text) {
		return View{Message: "Supply a nonempty search string of up to 512 UTF-8 bytes."}
	}

	finder, ok := engine.(browserTextFinder)
	if !ok {
		return View{Message: "This browser renderer does not support find in page."}
	}
	result, err := finder.FindText(ctx, *options)
	if err != nil {
		return View{Message: "The browser could not search the active document."}
	}

	return View{Ready: true, Find: &result}
}
