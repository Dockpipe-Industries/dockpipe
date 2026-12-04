package workspacefiles

import (
	"bytes"
	"context"
	"regexp"
	"unicode/utf8"

	contract "dockpipe/src/lib/domain/workspacefiles"
)

func findText(ctx context.Context, content []byte, search contract.TextSearch, result Result) (Result, error) {
	if !utf8.Valid(content) || bytes.IndexByte(content, 0) >= 0 {
		return Result{}, contract.ErrNotText
	}
	if search.Offset > len(content) || search.Offset < len(content) && !utf8.RuneStart(content[search.Offset]) {
		return Result{}, ErrInvalidRequest
	}

	expression := regexp.QuoteMeta(search.Query)
	if !search.CaseSensitive {
		expression = "(?i)" + expression
	}
	literal, err := regexp.Compile(expression)
	if err != nil {
		return Result{}, ErrInvalidRequest
	}
	limit := search.Limit
	if limit == 0 {
		limit = contract.MaxSearchMatches
	}
	matches := literal.FindAllIndex(content[search.Offset:], limit+1)
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}

	result.Metadata = &FileMetadata{Size: len(content)}
	result.Range = &ReadRange{Offset: search.Offset, NextOffset: len(content), Done: len(matches) <= limit}
	if !result.Range.Done {
		matches = matches[:limit]
		result.Range.NextOffset = search.Offset + matches[len(matches)-1][1]
	}
	for _, match := range matches {
		result.Matches = append(result.Matches, contract.TextMatch{Offset: search.Offset + match[0], Length: match[1] - match[0]})
	}
	return result, nil
}
