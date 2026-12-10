package components

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	zone "github.com/lrstanley/bubblezone"
	"github.com/thero-sgit/glyn/internal/ai/common"
	"github.com/thero-sgit/glyn/internal/ui/api"
	"github.com/thero-sgit/glyn/internal/ui/library"
)

type UIEvent struct {
	HistoryIdx        int
	Done              bool
	showResult        bool
	approvalResolved  bool
	approvalApproved  bool
	approvalSelection int
	//
	spinner    spinner.Model
	e          common.Event
	args       string
	viewDirty  bool
	cachedView string
}

func NewUIEvent(index int, event common.Event) *UIEvent {
	s := spinner.New()
	s.Spinner = spinner.Pulse

	return &UIEvent{
		HistoryIdx: index,
		spinner:    s,
		e:          event,
		args:       toolStartArgs(event),
		viewDirty:  true,
	}
}

func (u *UIEvent) Init() tea.Cmd {
	return nil
}

func (u *UIEvent) resolveApproval(approval common.ToolApproval, decision common.ToolApprovalDecision) {
	if u.approvalResolved {
		return
	}
	u.approvalResolved = true
	u.approvalApproved = decision != common.ToolApprovalDeny
	u.viewDirty = true
	select {
	case approval.Response <- decision:
	default:
	}
}

func (u *UIEvent) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	u.viewDirty = true
	switch msg := msg.(type) {
	case tea.MouseMsg:
		if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft {
			if result, ok := u.e.(common.ToolDone); ok && result.Result != "" &&
				zone.Get(u.resultZone()).InBounds(msg) {
				u.showResult = !u.showResult
			}
			if approval, ok := u.e.(common.ToolApproval); ok && !u.approvalResolved {
				if zone.Get(u.approveZone()).InBounds(msg) {
					u.approvalSelection = 0
					u.resolveApproval(approval, common.ToolApprovalApprove)
				}
				if zone.Get(u.denyZone()).InBounds(msg) {
					u.approvalSelection = 1
					u.resolveApproval(approval, common.ToolApprovalDeny)
				}
				if zone.Get(u.approveAllZone()).InBounds(msg) {
					u.approvalSelection = 2
					u.resolveApproval(approval, common.ToolApprovalApproveAll)
				}
			}
		}

	case tea.KeyMsg:
		if approval, ok := u.e.(common.ToolApproval); ok && !u.approvalResolved {
			switch msg.String() {
			case "left":
				u.approvalSelection = (u.approvalSelection + 2) % 3
			case "right":
				u.approvalSelection = (u.approvalSelection + 1) % 3
			case "y":
				u.approvalSelection = 0
				u.resolveApproval(approval, common.ToolApprovalApprove)
			case "n", "esc":
				u.approvalSelection = 1
				u.resolveApproval(approval, common.ToolApprovalDeny)
			case "a":
				u.approvalSelection = 2
				u.resolveApproval(approval, common.ToolApprovalApproveAll)
			case "enter":
				decision := common.ToolApprovalApprove
				switch u.approvalSelection {
				case 1:
					decision = common.ToolApprovalDeny
				case 2:
					decision = common.ToolApprovalApproveAll
				}
				u.resolveApproval(approval, decision)
			}
		}

	case api.TickMsg60:
		var cmd tea.Cmd
		u.spinner, cmd = u.spinner.Update(spinner.TickMsg{})

		return u, cmd

	case common.Event:
		switch e := msg.(type) {
		case common.ToolApproval:
			if start, ok := u.e.(common.ToolStart); ok && start.ID == e.ID {
				u.e = e
				u.args = e.Args
				u.viewDirty = true
			}
		case common.ToolDone:
			if start, ok := u.e.(common.ToolStart); ok && start.ID == e.ID {
				u.e = e
				u.Done = true
			}
			if approval, ok := u.e.(common.ToolApproval); ok && approval.ID == e.ID {
				u.e = e
				u.Done = true
			}
		}

		return u, nil
	}

	return u, nil
}

func (u *UIEvent) View() string {
	if !u.viewDirty {
		return u.cachedView
	}

	var name, detail string
	switch event := u.e.(type) {
	case common.ToolStart:
		name = toolLabel(event.Name)
		detail = toolDetail(u.args)
	case common.ToolApproval:
		name = toolLabel(event.Name)
		detail = toolDetail(u.args)
	case common.ToolDone:
		name = toolLabel(event.Name)
		detail = toolDetail(u.args)
	default:
		name = u.e.Pretty()
	}

	status := u.spinner.View()
	if u.Done {
		status = "✓"
	}

	line := fmt.Sprintf("  %s %s", status, name)
	if detail != "" {
		line += " " + library.SubtleStyle.Render(detail)
	}
	if _, ok := u.e.(common.ToolApproval); ok {
		if u.approvalResolved {
			statusText := "Denied"
			if u.approvalApproved {
				statusText = "Approved"
			}
			line = lipgloss.JoinVertical(lipgloss.Left, line, library.SubtleStyle.MarginLeft(4).Render(statusText))
		} else {
			approveStyle := library.SubtleStyle
			denyStyle := library.SubtleStyle
			approveAllStyle := library.SubtleStyle
			switch u.approvalSelection {
			case 0:
				approveStyle = library.HighlighedStyle
			case 1:
				denyStyle = library.HighlighedStyle
			default:
				approveAllStyle = library.HighlighedStyle
			}
			approve := zone.Mark(u.approveZone(), approveStyle.Render("[Approve]"))
			deny := zone.Mark(u.denyZone(), denyStyle.Render("[Deny]"))
			approveAll := zone.Mark(u.approveAllZone(), approveAllStyle.Render("[Approve all for this session]"))
			line = lipgloss.JoinVertical(lipgloss.Left, line,
				lipgloss.JoinHorizontal(lipgloss.Left,
					library.SubtleStyle.MarginLeft(4).Render("Allow this command? "),
					approve,
					" ",
					deny,
					" ",
					approveAll,
					library.SubtleStyle.Render("  (←/→, enter; y/n/a)"),
				),
			)
		}
	}
	if result, ok := u.e.(common.ToolDone); ok && result.Result != "" {
		toggle := "› Result"
		if u.showResult {
			toggle = "⌄ Result"
		}
		resultToggle := zone.Mark(u.resultZone(), library.SubtleStyle.MarginLeft(4).Render(toggle))
		line = lipgloss.JoinVertical(lipgloss.Left, line, resultToggle)
		if u.showResult {
			resultLine := toolResultView(eventName(u.e), result.Result)
			line = lipgloss.JoinVertical(lipgloss.Left, line, resultLine)
		}
	}
	u.cachedView = lipgloss.NewStyle().MarginBottom(1).Render(line)
	u.viewDirty = false
	return u.cachedView
}

func toolStartArgs(event common.Event) string {
	if start, ok := event.(common.ToolStart); ok {
		return start.Args
	}
	if approval, ok := event.(common.ToolApproval); ok {
		return approval.Args
	}
	return ""
}

func (u *UIEvent) resultZone() string {
	var id string
	switch event := u.e.(type) {
	case common.ToolStart:
		id = event.ID
	case common.ToolApproval:
		id = event.ID
	case common.ToolDone:
		id = event.ID
	}
	return fmt.Sprintf("%d-tool-result-%s", u.HistoryIdx, id)
}

func (u *UIEvent) approveZone() string {
	id := ""
	if approval, ok := u.e.(common.ToolApproval); ok {
		id = approval.ID
	}
	return fmt.Sprintf("%d-tool-approve-%s", u.HistoryIdx, id)
}

func (u *UIEvent) denyZone() string {
	id := ""
	if approval, ok := u.e.(common.ToolApproval); ok {
		id = approval.ID
	}
	return fmt.Sprintf("%d-tool-deny-%s", u.HistoryIdx, id)
}

func (u *UIEvent) approveAllZone() string {
	id := ""
	if approval, ok := u.e.(common.ToolApproval); ok {
		id = approval.ID
	}
	return fmt.Sprintf("%d-tool-approve-all-%s", u.HistoryIdx, id)
}

func toolLabel(name string) string {
	switch name {
	case "read_file":
		return "Read"
	case "web_search":
		return "Search"
	case "tree":
		return "File Tree"
	case "find":
		return "Find"
	case "shell":
		return "Shell"
	default:
		return strings.ReplaceAll(name, "_", " ")
	}
}

func toolDetail(value string) string {
	var args struct {
		Path     string `json:"path"`
		Query    string `json:"query"`
		Re       string `json:"re"`
		Expected string `json:"expected"`
		Context  *int   `json:"context"`
		Offset   int    `json:"offset"`
		Limit    int    `json:"limit"`
		Depth    int    `json:"depth"`
		Cmd      string `json:"cmd"`
	}
	if json.Unmarshal([]byte(value), &args) == nil {
		if args.Re != "" {
			details := []string{truncateDetail(args.Re, 80)}
			if args.Path != "" {
				details = append(details, "in "+args.Path)
			}
			if args.Expected != "" && args.Expected != "lines" {
				details = append(details, args.Expected)
				if args.Expected == "context" && args.Context != nil {
					details = append(details, fmt.Sprintf("%d context lines", *args.Context))
				}
			}
			return "(" + strings.Join(details, ", ") + ")"
		}
		if args.Path != "" {
			if args.Offset > 0 || args.Limit > 0 {
				return fmt.Sprintf("(%s, lines %d to %d)", args.Path, args.Offset, args.Limit)
			}
			detail := "(" + args.Path
			if args.Depth > 0 {
				detail += fmt.Sprintf(", depth %d", args.Depth)
			}
			return detail + ")"
		}
		if args.Query != "" {
			return "(" + args.Query + ")"
		}
		if args.Depth > 0 {
			return fmt.Sprintf("(depth %d)", args.Depth)
		}
		if args.Cmd != "" {
			cmd := strings.Join(strings.Fields(args.Cmd), " ")
			return "(" + truncateDetail(cmd, 120) + ")"
		}
	}
	return truncateDetail(value, 120)
}

func eventName(event common.Event) string {
	switch event := event.(type) {
	case common.ToolStart:
		return event.Name
	case common.ToolApproval:
		return event.Name
	case common.ToolDone:
		return event.Name
	default:
		return ""
	}
}

func toolResultView(toolName, result string) string {
	result = trimToolResultWrapper(result)
	if toolName == "read_file" {
		return library.SubtleStyle.MarginLeft(6).Render(formatReadResultLines(result, 320))
	}
	if toolName != "web_search" {
		return library.SubtleStyle.MarginLeft(6).Render(formatToolResultLines(result, 320))
	}
	var response struct {
		WebPages struct {
			Values []struct {
				Name        string `json:"name"`
				URL         string `json:"url"`
				DisplayURL  string `json:"displayUrl"`
				Snippet     string `json:"snippet"`
				Text        string `json:"text"`
				DatePublish string `json:"datePublished"`
			} `json:"value"`
		} `json:"webPages"`
	}
	if err := json.Unmarshal([]byte(result), &response); err != nil || len(response.WebPages.Values) == 0 {
		return library.SubtleStyle.MarginLeft(6).Render(formatToolResultLines(result, 320))
	}

	var entries []string
	for index, item := range response.WebPages.Values {
		if index == 5 {
			entries = append(entries, library.SubtleStyle.Render(fmt.Sprintf("… and %d more results", len(response.WebPages.Values)-index)))
			break
		}
		title := item.Name
		if title == "" {
			title = item.URL
		}
		entry := lipgloss.JoinVertical(
			lipgloss.Left,
			library.HighlighedStyle.Render(fmt.Sprintf("%d. %s", index+1, title)),
			library.SubtleStyle.MarginLeft(3).Render(firstNonEmpty(item.DisplayURL, item.URL)),
		)
		snippet := firstNonEmpty(item.Snippet, item.Text)
		if snippet != "" {
			entry = lipgloss.JoinVertical(lipgloss.Left, entry, library.SubtleStyle.MarginLeft(3).Render(truncateDetail(snippet, 180)))
		}
		if item.DatePublish != "" {
			entry = lipgloss.JoinVertical(lipgloss.Left, entry, library.SubtleStyle.MarginLeft(3).Render(item.DatePublish))
		}
		entries = append(entries, entry)
	}

	return lipgloss.NewStyle().MarginLeft(6).Render(lipgloss.JoinVertical(lipgloss.Left, entries...))
}

func trimToolResultWrapper(result string) string {
	result = strings.TrimSpace(result)
	openEnd := strings.Index(result, ">\n")
	if strings.HasPrefix(result, "<tool_results:") && openEnd > 0 {
		result = result[openEnd+2:]
		result = strings.TrimPrefix(result, "\n")
		const suffix = "<tool_results>"
		result = strings.TrimSuffix(result, suffix)
		result = strings.TrimSuffix(result, "\n")
		return result
	}
	result = strings.TrimSpace(result)
	return result
}

func formatToolResultLines(result string, limit int) string {
	result = truncateDetail(result, limit)
	lines := strings.Split(result, "\n")
	if len(lines) == 0 {
		return "⎿ "
	}

	lines[0] = "⎿ " + lines[0]
	for i := 1; i < len(lines); i++ {
		lines[i] = "  " + lines[i]
	}
	return strings.Join(lines, "\n")
}

func formatReadResultLines(result string, limit int) string {
	runes := []rune(strings.TrimSuffix(result, "\n"))
	if len(runes) > limit {
		runes = []rune(string(runes[:limit]))
	}
	result = string(runes)
	lines := strings.Split(strings.TrimSuffix(result, "\n"), "\n")
	for i, line := range lines {
		if i == 0 {
			lines[i] = "⎿" + strings.TrimRight(line, " ")
			continue
		}
		lines[i] = " " + strings.TrimRight(line, " ")
	}
	return strings.Join(lines, "\n")
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func truncateDetail(value string, limit int) string {
	value = strings.TrimSpace(value)
	runes := []rune(value)
	if len(runes) > limit {
		return string(runes[:limit]) + "…"
	}
	return value
}
