package ui

import "github.com/charmbracelet/lipgloss"

// Catppuccin Mocha palette
var (
	colBase     = lipgloss.Color("#1e1e2e")
	colSurface  = lipgloss.Color("#313244")
	colSurface1 = lipgloss.Color("#45475a")
	colOverlay  = lipgloss.Color("#6c7086")
	colText    = lipgloss.Color("#cdd6f4")
	colSubtext = lipgloss.Color("#a6adc8")
	colBlue    = lipgloss.Color("#89b4fa")
	colMauve   = lipgloss.Color("#cba6f7")
	colGreen   = lipgloss.Color("#a6e3a1")
	colYellow  = lipgloss.Color("#f9e2af")
	colRed     = lipgloss.Color("#f38ba8")

	styleInput = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colBlue).
			Padding(0, 1).
			Foreground(colText)

	styleSelected = lipgloss.NewStyle().
			Background(colSurface).
			Foreground(colText).
			Bold(true).
			PaddingLeft(1)

	styleNormal = lipgloss.NewStyle().
			Foreground(colText).
			PaddingLeft(1)

	styleDim = lipgloss.NewStyle().
			Foreground(colOverlay)

	styleBranch = lipgloss.NewStyle().
			Foreground(colMauve)

	styleSessionActive = lipgloss.NewStyle().
				Foreground(colGreen)

	styleSpinner = lipgloss.NewStyle().
			Foreground(colBlue)

	styleWorktreeItem = lipgloss.NewStyle().
				Foreground(colSubtext).
				PaddingLeft(3)

	styleWorktreeSelected = lipgloss.NewStyle().
				Background(colSurface).
				Foreground(colSubtext).
				PaddingLeft(3)

	styleVisual = lipgloss.NewStyle().
			Background(colOverlay).
			Foreground(colText).
			PaddingLeft(1)

	styleWorktreeVisual = lipgloss.NewStyle().
				Background(colOverlay).
				Foreground(colSubtext).
				PaddingLeft(3)

	styleDirty = lipgloss.NewStyle().
			Foreground(colYellow)

	styleMerged = lipgloss.NewStyle().
			Foreground(colGreen)

	stylePushed = lipgloss.NewStyle().
			Foreground(colBlue)

	styleLastCommit = lipgloss.NewStyle().
			Foreground(colOverlay)

	styleResource = lipgloss.NewStyle().
			Foreground(colOverlay)

	styleResourceWarn = lipgloss.NewStyle().
				Foreground(colYellow)

	styleResourceHigh = lipgloss.NewStyle().
				Foreground(colRed)

	styleIconGit = lipgloss.NewStyle().
			Foreground(colBlue)

	styleIconMonorepo = lipgloss.NewStyle().
				Foreground(colMauve)

	styleIconDir = lipgloss.NewStyle().
			Foreground(colSubtext)

	styleTreeGuide = lipgloss.NewStyle().
			Foreground(colSurface1)

	styleClaudeWaiting = lipgloss.NewStyle().
				Foreground(colGreen)

	styleClaudeAttention = lipgloss.NewStyle().
				Foreground(colRed)

	// Agent row states, Herd vocabulary: idle=grey, working=green, blocked=red.
	styleAgentIdle = lipgloss.NewStyle().
			Foreground(colOverlay)

	styleAgentWorking = lipgloss.NewStyle().
				Foreground(colGreen)

	styleAgentBlocked = lipgloss.NewStyle().
				Foreground(colRed)

	// Agent window name, shown right-aligned after the main element (the
	// agent-provided title) as an accented label naming the tool.
	styleAgentName = lipgloss.NewStyle().
			Foreground(colMauve)

	styleHints = lipgloss.NewStyle().
			Foreground(colOverlay).
			PaddingLeft(1)

	styleHintBorder = lipgloss.NewStyle().
			Foreground(colSurface1)

	styleHintKey = lipgloss.NewStyle().
			Foreground(colBlue)

	styleHintGlobalKey = lipgloss.NewStyle().
				Foreground(colMauve)

	styleHintDesc = lipgloss.NewStyle().
			Foreground(colOverlay)

	styleErrorBorder = lipgloss.NewStyle().
				Foreground(colRed)

	styleErrorText = lipgloss.NewStyle().
			Foreground(colRed)

	styleStatusBorder = lipgloss.NewStyle().
				Foreground(colBlue)

	styleStatusText = lipgloss.NewStyle().
			Foreground(colText)

	styleAccentSelected = lipgloss.NewStyle().
				Foreground(colBlue).
				Background(colSurface).
				Bold(true)

	styleAccentVisual = lipgloss.NewStyle().
				Foreground(colMauve).
				Background(colSurface1).
				Bold(true)

	styleMatch = lipgloss.NewStyle().
			Foreground(colYellow).
			Bold(true)

	styleTitle = lipgloss.NewStyle().
			Foreground(colBlue).
			Bold(true).
			PaddingLeft(1).
			PaddingBottom(1)

	styleTabActive = lipgloss.NewStyle().
			Background(colGreen).
			Foreground(colBase).
			Bold(true).
			Padding(0, 1)

	styleTabInactive = lipgloss.NewStyle().
				Background(colSurface).
				Foreground(colSubtext).
				Padding(0, 1)

	styleSeparator = lipgloss.NewStyle().
			Foreground(colSurface)
)

const (
	iconGit      = ""
	iconDir      = ""
	iconWorktree = ""
	iconMonorepo = ""
	iconDirty    = "*"
	iconMerged   = "✓"
	iconPushed   = "↑"

	iconAgent = "◇"

	iconClaudeWaiting   = "◆"
	iconClaudeAttention = "!"
)

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
