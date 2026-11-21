package ui

import (
	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textarea"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	zone "github.com/lrstanley/bubblezone"
	aiCommon "github.com/thero-sgit/glyn/internal/ai/common"
	"github.com/thero-sgit/glyn/internal/common"
	"github.com/thero-sgit/glyn/internal/ui/api"
	"github.com/thero-sgit/glyn/internal/ui/submodels"
	"github.com/thero-sgit/glyn/internal/ui/submodels/components"
)

type Model struct {
	width          int
	height         int
	mHeight        int
	inputBoxHeight int
	textarea       textarea.Model
	prompt         string
	modelsSpinner  spinner.Model
	modelsLoading  bool
	sessionSpinner spinner.Model
	sessionLoading bool
	tokensUsed     int
	tokenLimit     int

	//
	handler api.Handler

	//
	slashCmdCon  components.Selector
	fileSelector components.FileSelector

	// Screens
	chatScreen     tea.Model
	helpScreen     tea.Model
	sessionsScreen tea.Model
	llmsScreen     tea.Model

	focused *tea.Model
}

func InitialModel() *Model {
	h := api.NewHandler()
	tokensUsed, tokenLimit := aiCommon.TokenUsageLastMinute()
	modelsSpinner := spinner.New()
	modelsSpinner.Spinner = spinner.Dot
	sessionSpinner := spinner.New()
	sessionSpinner.Spinner = spinner.Dot

	model := Model{
		handler:        h,
		modelsSpinner:  modelsSpinner,
		modelsLoading:  true,
		sessionSpinner: sessionSpinner,
		tokensUsed:     tokensUsed,
		tokenLimit:     tokenLimit,
		slashCmdCon:    components.NewSelector("Command", "/", "/", "<command>", common.ListCmdMatches),
		fileSelector:   components.NewFileSelector(),
		helpScreen:     submodels.NewHelpModel(),
		sessionsScreen: submodels.NewSessionsScreen(),
		llmsScreen:     submodels.NewModelsModel(),
	}
	model.chatScreen = submodels.NewChatScreen(&model.handler)
	model.focused = &model.chatScreen

	return &model
}

func (m *Model) Init() tea.Cmd {
	return tea.Batch(m.handler.HandleGetModels(), api.DoModelsLoadingTick(), api.DoTokenUsageTick())
}

func (m *Model) Close() error {
	return m.handler.Session.Close()
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		return m.handleWindowSize(msg)

	case tea.MouseMsg:
		return m.handleMouseAction(msg)

	case tea.KeyMsg:
		return m.handleKeyMsg(msg)

	case api.ErrorMsg:
		return m.handleErrMsg(msg)

	case api.ModelsCmd:
		return m.handleModelsCmd(msg)

	case api.ModelsLoadingTick:
		return m.handleModelsLoadingTick()

	case api.SessionLoadingTick:
		return m.handleSessionLoadingTick()

	case api.TokenUsageTick:
		m.tokensUsed, m.tokenLimit = aiCommon.TokenUsageLastMinute()
		return m, api.DoTokenUsageTick()

	case api.TickMsg20:
		return m.handleTick20(msg)

	case api.TickMsg50:
		return m.handleTick50(msg)

	case api.TickMsg60:
		return m.handleTick60(msg)

	case api.ResponseChunkCmd:
		return m.handleResponseChunkCmd(msg)

	case api.EventCmd:
		return m.handleEvent(msg)

	case api.GetSessionHistory:
		return m.handleGetSessionHistory(msg)

	case api.ContinueSessionMsg:
		return m.handleContinueSession(msg)

	default:
		focused := *m.focused
		focused.Update(msg)
		return m, nil
	}
}

func (m *Model) View() string {
	if m.width == 0 || m.height == 0 {
		return "IniTializing screen..."
	}

	headerHeight := 2
	footerHeight := 1
	inputBox := m.inputBox()

	var content string
	if m.sessionLoading {
		loading := lipgloss.JoinHorizontal(
			lipgloss.Center,
			m.sessionSpinner.View(),
			" Loading session...",
		)
		content = lipgloss.NewStyle().
			Width(max(0, m.width-4)).
			Height(m.mHeight).
			Align(lipgloss.Center, lipgloss.Center).
			Render(loading)
	} else {
		content = lipgloss.NewStyle().Padding(0, 2, 0, 2).Height(m.mHeight).Render((*m.focused).View())
	}
	screen := lipgloss.JoinVertical(lipgloss.Left, m.headerBar(headerHeight), content, inputBox, m.footerBar(footerHeight))

	return zone.Scan(screen)
}
