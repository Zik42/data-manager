package tui

import (
	"github.com/charmbracelet/bubbles/table"
	"github.com/charmbracelet/lipgloss"
)

type styles struct {
	header lipgloss.Style
	title  lipgloss.Style
	dim    lipgloss.Style
	ok     lipgloss.Style
	err    lipgloss.Style
	accent lipgloss.Style
	border lipgloss.Style
	key    lipgloss.Style
}

func newStyles(color bool) styles {
	plain := lipgloss.NewStyle()
	if !color {
		return styles{
			header: plain, title: plain, dim: plain, ok: plain,
			err: plain, accent: plain, border: plain, key: plain,
		}
	}
	return styles{
		header: lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("12")),
		title:  lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("14")),
		dim:    lipgloss.NewStyle().Foreground(lipgloss.Color("8")),
		ok:     lipgloss.NewStyle().Foreground(lipgloss.Color("10")),
		err:    lipgloss.NewStyle().Foreground(lipgloss.Color("9")),
		accent: lipgloss.NewStyle().Foreground(lipgloss.Color("13")),
		border: lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("8")),
		key:    lipgloss.NewStyle().Foreground(lipgloss.Color("11")),
	}
}

func newTableStyles(color bool) table.Styles {
	s := table.DefaultStyles()
	if !color {
		s.Header = lipgloss.NewStyle()
		s.Cell = lipgloss.NewStyle()
		s.Selected = lipgloss.NewStyle().Reverse(true)
		return s
	}
	s.Header = s.Header.
		BorderStyle(lipgloss.NormalBorder()).
		BorderForeground(lipgloss.Color("8")).
		BorderBottom(true).
		Bold(true).
		Foreground(lipgloss.Color("12"))
	s.Selected = s.Selected.
		Foreground(lipgloss.Color("0")).
		Background(lipgloss.Color("12")).
		Bold(false)
	return s
}
