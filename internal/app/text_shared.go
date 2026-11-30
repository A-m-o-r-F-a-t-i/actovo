package app

import "github.com/A-m-o-r-F-a-t-i/actovo/internal/textutil"

func truncateString(value string, maxBytes int) string {
	return textutil.SafeTruncateString(value, maxBytes).Text
}
