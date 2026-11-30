package app

import toolcore "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/core"

func remarshal(input, output any) error {
	return toolcore.Remarshal(input, output)
}
