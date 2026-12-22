package desktop

import (
	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/workspace"
)

type csvTable = kit.CSVTable

func parseCSV(text string, comma rune) csvTable { return kit.ParseCSV(text, comma) }
func isCSV(p string) bool                       { return workspace.IsCSV(p) }
func csvComma(p string) rune                    { return kit.CSVComma(p) }
