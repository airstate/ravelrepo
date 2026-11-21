package cli

import (
	"charm.land/lipgloss/v2"
	"charm.land/lipgloss/v2/table"
)

// newTable is a padded, rounded table; headers are bold only when colour
// is on, since lipgloss always emits the escape codes it is given.
func (app *App) newTable(headers ...string) *table.Table {
	return table.New().
		Border(lipgloss.RoundedBorder()).
		Headers(headers...).
		StyleFunc(func(row, _ int) lipgloss.Style {
			cell := lipgloss.NewStyle().Padding(0, 1)
			if row == table.HeaderRow && app.Printer.Color {
				return cell.Bold(true)
			}
			return cell
		})
}
