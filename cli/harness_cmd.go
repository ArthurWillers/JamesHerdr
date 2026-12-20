package main

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"james-herdr/internal/harness"
)

func newHarnessRegistry() *harness.Registry {
	cfg := loadConfig()
	defAgent, _ := cfg["defaultAgent"].(string)
	return harness.NewDefaultRegistry(defAgent)
}

func harnessErr(err error) int {
	if errors.Is(err, harness.ErrNotSupported) {
		return outErr("not_supported", err.Error())
	}
	return outErr("harness_error", err.Error())
}

func projectFoldersByNeedle(projArg string) []string {
	if strings.TrimSpace(projArg) == "" {
		return nil
	}
	doc := loadProjects()
	idx := findProjectIdx(doc, projArg)
	if idx < 0 {
		return nil
	}
	var out []string
	for _, f := range doc.Projects[idx].Folders {
		if p := expandHome(f.Path); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func runHarness(args []string) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		printHarnessHelp()
		return 0
	}
	reg := newHarnessRegistry()
	sub := args[0]
	rest := args[1:]

	switch sub {
	case "list", "ls":
		includeAll := false
		for _, a := range rest {
			if a == "--all" {
				includeAll = true
			}
		}
		items := reg.List(includeAll)
		if agentMode {
			return outOK(map[string]any{"harnesses": items, "default": reg.ResolveDefaultID()}, "")
		}
		if len(items) == 0 {
			fmt.Println("(no installed harnesses detected)")
			return 0
		}
		for _, h := range items {
			def := ""
			if h.IsDefault {
				def = " (default)"
			}
			status := "installed"
			if !h.Installed {
				status = "not installed"
			}
			fmt.Printf("%-14s  %-14s  %-13s  %s%s\n", h.ID, h.Name, status, h.BinPath, def)
		}
		return 0

	case "models":
		return runHarnessModels(reg, rest)

	case "launch-cmd":
		return runHarnessLaunchCmd(reg, rest)

	case "launch-spec":
		return runHarnessLaunchSpec(reg, rest)

	case "installed":
		return runHarnessInstalled()

	case "conversations", "conv", "convs":
		return runHarnessConversations(reg, rest)

	case "artifacts", "artifact":
		return runHarnessArtifacts(reg, rest)

	case "subagents", "subagent":
		return runHarnessSubagents(reg, rest)

	case "files", "timeline":
		return runHarnessFiles(reg, rest)

	case "status":
		return runHarnessStatus(reg, rest)

	case "customizations", "custom":
		return runHarnessCustomizations(reg, rest)

	case "plugins", "plugin":
		return runHarnessPlugins(reg, rest)

	case "skills", "skill":
		return runHarnessSkills(reg, rest)

	case "rules", "rule":
		return runHarnessRules(reg, rest)

	case "mcp":
		return runHarnessMCP(reg, rest)

	case "policy", "policies":
		return runHarnessPolicy(reg, rest)

	default:
		return outErr("unknown_command", fmt.Sprintf("Unknown harness subcommand: %s", sub))
	}
}

func runHarnessModels(reg *harness.Registry, args []string) int {
	var hName string
	refresh := false
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--harness", "-H":
			if i+1 < len(args) {
				i++
				hName = args[i]
			}
		case "--refresh":
			refresh = true
		}
	}
	ad, err := reg.Get(hName)
	if err != nil {
		return harnessErr(err)
	}
	models, err := ad.ListModels(refresh)
	if err != nil {
		return harnessErr(err)
	}
	if agentMode {
		return outOK(map[string]any{"harness": ad.ID(), "models": models}, "")
	}
	for _, m := range models {
		mark := " "
		if m.Default {
			mark = "*"
		}
		fmt.Printf("%s %-32s  %s\n", mark, m.ID, m.Label)
	}
	return 0
}

func runHarnessLaunchCmd(reg *harness.Registry, args []string) int {
	var hName string
	var req harness.LaunchRequest
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--harness", "-H":
			if i+1 < len(args) {
				i++
				hName = args[i]
			}
		case "--model":
			if i+1 < len(args) {
				i++
				req.Model = args[i]
			}
		case "--mode":
			if i+1 < len(args) {
				i++
				req.Mode = args[i]
			}
		case "--effort":
			if i+1 < len(args) {
				i++
				req.Effort = args[i]
			}
		case "--sandbox":
			req.Sandbox = true
		case "--skip-permissions":
			req.SkipPerms = true
		case "--prompt":
			if i+1 < len(args) {
				i++
				req.Prompt = args[i]
			}
		case "--cwd":
			if i+1 < len(args) {
				i++
				req.Cwd = args[i]
			}
		case "--add-dir":
			if i+1 < len(args) {
				i++
				req.ExtraDirs = append(req.ExtraDirs, args[i])
			}
		}
	}
	ad, err := reg.Get(hName)
	if err != nil {
		return harnessErr(err)
	}
	spec, err := ad.BuildLaunch(req)
	if err != nil {
		return harnessErr(err)
	}
	return outOK(spec, strings.Join(spec.Argv, " "))
}

func runHarnessConversations(reg *harness.Registry, args []string) int {
	if len(args) == 0 {
		args = []string{"list"}
	}
	sub := args[0]
	rest := args[1:]

	switch sub {
	case "list", "ls":
		var hName, projArg, folderArg, queryArg, parentArg string
		includeArchived, includeChildren := false, false
		limit := 30
		for i := 0; i < len(rest); i++ {
			switch rest[i] {
			case "--harness", "-H":
				if i+1 < len(rest) {
					i++
					hName = rest[i]
				}
			case "--project":
				if i+1 < len(rest) {
					i++
					projArg = rest[i]
				}
			case "--folder", "--cwd":
				if i+1 < len(rest) {
					i++
					folderArg = rest[i]
				}
			case "--query", "-q":
				if i+1 < len(rest) {
					i++
					queryArg = rest[i]
				}
			case "--parent":
				if i+1 < len(rest) {
					i++
					parentArg = rest[i]
				}
			case "--include-archived":
				includeArchived = true
			case "--include-children":
				includeChildren = true
			case "--limit", "-n":
				if i+1 < len(rest) {
					i++
					if n, err := strconv.Atoi(rest[i]); err == nil && n > 0 {
						limit = n
					}
				}
			}
		}
		filter := harness.ConvFilter{
			Folder:          folderArg,
			Folders:         projectFoldersByNeedle(projArg),
			Query:           queryArg,
			IncludeArchived: includeArchived,
			IncludeChildren: includeChildren,
			ParentID:        parentArg,
			Limit:           limit,
		}
		var convs []harness.Conversation
		var err error
		if hName == "" || strings.EqualFold(hName, "all") {
			convs, err = reg.ListAllConversations(filter)
		} else {
			ad, gerr := reg.Get(hName)
			if gerr != nil {
				return harnessErr(gerr)
			}
			convs, err = ad.ListConversations(filter)
		}
		if err != nil {
			return harnessErr(err)
		}
		if convs == nil {
			convs = []harness.Conversation{}
		}
		if agentMode {
			return outOK(map[string]any{"conversations": convs}, "")
		}
		if len(convs) == 0 {
			fmt.Println("(no conversations)")
			return 0
		}
		for _, c := range convs {
			pin := " "
			if c.Pinned {
				pin = "*"
			}
			fmt.Printf("%s %-12s %-8s %-8s %s\n", pin, c.Harness, c.Status, c.ID[:min(8, len(c.ID))], c.Title)
		}
		return 0

	case "get":
		var hName, id string
		for i := 0; i < len(rest); i++ {
			if (rest[i] == "--harness" || rest[i] == "-H") && i+1 < len(rest) {
				i++
				hName = rest[i]
			} else if id == "" {
				id = rest[i]
			}
		}
		if id == "" {
			return outErr("usage", "Usage: jh harness conversations get <id> [--harness H]")
		}
		ad, err := reg.Get(hName)
		if err != nil {
			return harnessErr(err)
		}
		conv, err := ad.GetConversation(id)
		if err != nil {
			return harnessErr(err)
		}
		return outOK(conv, fmt.Sprintf("%s  [%s]  %s", conv.ID, conv.Status, conv.Title))

	case "update":
		var hName, id string
		var patch harness.ConvPatch
		for i := 0; i < len(rest); i++ {
			switch rest[i] {
			case "--harness", "-H":
				if i+1 < len(rest) {
					i++
					hName = rest[i]
				}
			case "--title":
				if i+1 < len(rest) {
					i++
					v := rest[i]
					patch.Title = &v
				}
			case "--pin":
				v := true
				patch.Pinned = &v
			case "--unpin":
				v := false
				patch.Pinned = &v
			case "--archive":
				v := true
				patch.Archived = &v
			case "--unarchive":
				v := false
				patch.Archived = &v
			case "--star":
				v := true
				patch.Starred = &v
			case "--unstar":
				v := false
				patch.Starred = &v
			default:
				if id == "" {
					id = rest[i]
				}
			}
		}
		if id == "" {
			return outErr("usage", "Usage: jh harness conversations update <id> [--title T] [--pin|--unpin] [--archive|--unarchive] [--star|--unstar]")
		}
		ad, err := reg.Get(hName)
		if err != nil {
			return harnessErr(err)
		}
		conv, err := ad.UpdateConversation(id, patch)
		if err != nil {
			return harnessErr(err)
		}
		return outOK(conv, fmt.Sprintf("Updated conversation %s (%s).", conv.ID, conv.Title))

	case "delete", "rm":
		var hName, id string
		for i := 0; i < len(rest); i++ {
			if (rest[i] == "--harness" || rest[i] == "-H") && i+1 < len(rest) {
				i++
				hName = rest[i]
			} else if id == "" {
				id = rest[i]
			}
		}
		if id == "" {
			return outErr("usage", "Usage: jh harness conversations delete <id> [--harness H]")
		}
		ad, err := reg.Get(hName)
		if err != nil {
			return harnessErr(err)
		}
		if err := ad.DeleteConversation(id); err != nil {
			return harnessErr(err)
		}
		return outOK(map[string]any{"deleted": id, "harness": ad.ID()}, fmt.Sprintf("Deleted conversation %s.", id))

	case "resume-cmd":
		var hName, id string
		var req harness.LaunchRequest
		for i := 0; i < len(rest); i++ {
			switch rest[i] {
			case "--harness", "-H":
				if i+1 < len(rest) {
					i++
					hName = rest[i]
				}
			case "--model":
				if i+1 < len(rest) {
					i++
					req.Model = rest[i]
				}
			case "--mode":
				if i+1 < len(rest) {
					i++
					req.Mode = rest[i]
				}
			case "--effort":
				if i+1 < len(rest) {
					i++
					req.Effort = rest[i]
				}
			case "--cwd":
				if i+1 < len(rest) {
					i++
					req.Cwd = rest[i]
				}
			default:
				if id == "" {
					id = rest[i]
				}
			}
		}
		if id == "" {
			return outErr("usage", "Usage: jh harness conversations resume-cmd <id> [--harness H] [--model M]")
		}
		ad, err := reg.Get(hName)
		if err != nil {
			return harnessErr(err)
		}
		spec, err := ad.BuildResume(id, req)
		if err != nil {
			return harnessErr(err)
		}
		return outOK(spec, strings.Join(spec.Argv, " "))

	default:
		return outErr("unknown_command", fmt.Sprintf("Unknown conversations subcommand: %s", sub))
	}
}

func runHarnessArtifacts(reg *harness.Registry, args []string) int {
	if len(args) == 0 {
		return outErr("usage", "Usage: jh harness artifacts <list|read> <conv-id> [rel-path] [--harness H]")
	}
	sub := args[0]
	rest := args[1:]
	var hName string
	var pos []string
	for i := 0; i < len(rest); i++ {
		if (rest[i] == "--harness" || rest[i] == "-H") && i+1 < len(rest) {
			i++
			hName = rest[i]
		} else {
			pos = append(pos, rest[i])
		}
	}
	ad, err := reg.Get(hName)
	if err != nil {
		return harnessErr(err)
	}
	switch sub {
	case "list", "ls":
		if len(pos) < 1 {
			return outErr("usage", "Usage: jh harness artifacts list <conv-id>")
		}
		items, err := ad.ListArtifacts(pos[0])
		if err != nil {
			return harnessErr(err)
		}
		if items == nil {
			items = []harness.Artifact{}
		}
		if agentMode {
			return outOK(map[string]any{"conversationId": pos[0], "harness": ad.ID(), "artifacts": items}, "")
		}
		if len(items) == 0 {
			fmt.Println("(no artifacts)")
			return 0
		}
		for _, a := range items {
			fmt.Printf("%-12s  %-30s  %s\n", a.Kind, a.RelPath, a.Summary)
		}
		return 0

	case "read", "get":
		if len(pos) < 2 {
			return outErr("usage", "Usage: jh harness artifacts read <conv-id> <rel-path>")
		}
		art, err := ad.ReadArtifact(pos[0], pos[1])
		if err != nil {
			return harnessErr(err)
		}
		if agentMode {
			return outOK(art, "")
		}
		fmt.Print(art.Content)
		return 0

	case "delete", "rm":
		if len(pos) < 2 {
			return outErr("usage", "Usage: jh harness artifacts delete <conv-id> <rel-path>")
		}
		if err := ad.DeleteArtifact(pos[0], pos[1]); err != nil {
			return harnessErr(err)
		}
		return outOK(map[string]any{"deleted": pos[1], "conversationId": pos[0], "harness": ad.ID()}, fmt.Sprintf("Deleted artifact %s.", pos[1]))

	default:
		return outErr("unknown_command", fmt.Sprintf("Unknown artifacts subcommand: %s", sub))
	}
}

func runHarnessSubagents(reg *harness.Registry, args []string) int {
	if len(args) > 0 && (args[0] == "messages" || args[0] == "msg" || args[0] == "log" || args[0] == "logs") {
		return runHarnessSubagentMessages(reg, args[1:])
	}
	var hName, convID, folderArg, projArg string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--harness", "-H":
			if i+1 < len(args) {
				i++
				hName = args[i]
			}
		case "--conv", "--conversation":
			if i+1 < len(args) {
				i++
				convID = args[i]
			}
		case "--folder", "--cwd":
			if i+1 < len(args) {
				i++
				folderArg = args[i]
			}
		case "--project":
			if i+1 < len(args) {
				i++
				projArg = args[i]
			}
		default:
			if !strings.HasPrefix(args[i], "-") && convID == "" {
				convID = args[i]
			}
		}
	}
	ad, err := reg.Get(hName)
	if err != nil {
		return harnessErr(err)
	}
	var convTitle, convStatus, convModel string
	if st, serr := ad.GetStatus(harness.StatusFilter{
		ConversationID: convID,
		Folder:         folderArg,
		Folders:        projectFoldersByNeedle(projArg),
	}); serr == nil && st != nil {
		if convID == "" {
			convID = st.ConversationID
		}
		convTitle = st.Title
		convStatus = st.Status
		convModel = st.Model
	}
	if convID == "" {
		if agentMode {
			return outOK(map[string]any{
				"conversationId": "",
				"title":          "",
				"status":         "none",
				"model":          "",
				"harness":        ad.ID(),
				"items":          []harness.SubagentRun{},
			}, "")
		}
		fmt.Println("(no active or recent conversation found)")
		return 0
	}
	items, err := ad.ListSubagents(convID)
	if err != nil {
		return harnessErr(err)
	}
	if items == nil {
		items = []harness.SubagentRun{}
	}
	if agentMode {
		return outOK(map[string]any{
			"conversationId": convID,
			"title":          convTitle,
			"status":         convStatus,
			"model":          convModel,
			"harness":        ad.ID(),
			"items":          items,
		}, "")
	}
	if len(items) == 0 {
		fmt.Println("(no subagents, workflows, or tasks)")
		return 0
	}
	for _, s := range items {
		fmt.Printf("%-9s  %-10s  %s\n", s.Kind, s.Status, s.Title)
	}
	return 0
}

func runHarnessSubagentMessages(reg *harness.Registry, args []string) int {
	var hName string
	var pos []string
	for i := 0; i < len(args); i++ {
		if (args[i] == "--harness" || args[i] == "-H") && i+1 < len(args) {
			i++
			hName = args[i]
		} else if !strings.HasPrefix(args[i], "-") {
			pos = append(pos, args[i])
		}
	}
	if len(pos) < 1 {
		return outErr("usage", "Usage: jh harness subagents messages <conv-id> [target-id] [--harness H]")
	}
	convID := pos[0]
	targetID := ""
	if len(pos) > 1 {
		targetID = pos[1]
	}
	ad, err := reg.Get(hName)
	if err != nil {
		return harnessErr(err)
	}
	msgs, err := ad.ReadSubagentMessages(convID, targetID)
	if err != nil {
		return harnessErr(err)
	}
	if msgs == nil {
		msgs = []harness.SubagentMessage{}
	}
	if agentMode {
		return outOK(map[string]any{
			"conversationId": convID,
			"targetId":       targetID,
			"harness":        ad.ID(),
			"messages":       msgs,
		}, "")
	}
	if len(msgs) == 0 {
		fmt.Println("(no messages or logs)")
		return 0
	}
	for _, m := range msgs {
		label := m.Kind
		if m.ToolName != "" {
			label = m.ToolName
		}
		fmt.Printf("[%d] %-12s  %s\n", m.StepIndex, label, m.Text)
	}
	return 0
}

func runHarnessFiles(reg *harness.Registry, args []string) int {
	var hName, convID string
	for i := 0; i < len(args); i++ {
		if (args[i] == "--harness" || args[i] == "-H") && i+1 < len(args) {
			i++
			hName = args[i]
		} else if convID == "" {
			convID = args[i]
		}
	}
	if convID == "" {
		return outErr("usage", "Usage: jh harness files <conv-id> [--harness H]")
	}
	ad, err := reg.Get(hName)
	if err != nil {
		return harnessErr(err)
	}
	items, err := ad.ListFileTouches(convID)
	if err != nil {
		return harnessErr(err)
	}
	if items == nil {
		items = []harness.FileTouch{}
	}
	if agentMode {
		return outOK(map[string]any{"conversationId": convID, "harness": ad.ID(), "files": items}, "")
	}
	if len(items) == 0 {
		fmt.Println("(no file edits recorded)")
		return 0
	}
	for _, f := range items {
		fmt.Printf("step %-4d  %-6s  %s\n", f.StepIndex, f.Action, f.Path)
	}
	return 0
}

func runHarnessStatus(reg *harness.Registry, args []string) int {
	var hName, convID, folderArg, projArg string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--harness", "-H":
			if i+1 < len(args) {
				i++
				hName = args[i]
			}
		case "--conv", "--conversation":
			if i+1 < len(args) {
				i++
				convID = args[i]
			}
		case "--folder", "--cwd":
			if i+1 < len(args) {
				i++
				folderArg = args[i]
			}
		case "--project":
			if i+1 < len(args) {
				i++
				projArg = args[i]
			}
		}
	}
	ad, err := reg.Get(hName)
	if err != nil {
		return harnessErr(err)
	}
	st, err := ad.GetStatus(harness.StatusFilter{
		ConversationID: convID,
		Folder:         folderArg,
		Folders:        projectFoldersByNeedle(projArg),
	})
	if err != nil {
		return harnessErr(err)
	}
	return outOK(st, fmt.Sprintf("%s  %s  model=%s  subagents=%d/%d", st.Harness, st.Status, st.Model, st.ActiveSubagents, st.TotalSubagents))
}

func runHarnessCustomizations(reg *harness.Registry, args []string) int {
	var hName, cwd string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--harness", "-H":
			if i+1 < len(args) {
				i++
				hName = args[i]
			}
		case "--cwd", "--folder":
			if i+1 < len(args) {
				i++
				cwd = args[i]
			}
		}
	}
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	ad, err := reg.Get(hName)
	if err != nil {
		return harnessErr(err)
	}
	plugins, _ := ad.ListPlugins()
	skills, _ := ad.ListSkills(cwd)
	rules, _ := ad.ListRules(cwd)
	mcps, _ := ad.ListMCP()
	if plugins == nil {
		plugins = []harness.Plugin{}
	}
	if skills == nil {
		skills = []harness.Skill{}
	}
	if rules == nil {
		rules = []harness.Rule{}
	}
	if mcps == nil {
		mcps = []harness.MCPServer{}
	}
	snap := harness.CustomizationsSnapshot{
		Harness: ad.ID(),
		Cwd:     cwd,
		Plugins: plugins,
		Skills:  skills,
		Rules:   rules,
		MCP:     mcps,
	}
	return outOK(snap, fmt.Sprintf("%s: %d plugins, %d skills, %d rules, %d MCP servers", snap.Harness, len(plugins), len(skills), len(rules), len(mcps)))
}

func runHarnessPlugins(reg *harness.Registry, args []string) int {
	if len(args) == 0 {
		args = []string{"list"}
	}
	sub := args[0]
	rest := args[1:]
	var hName string
	var pos []string
	for i := 0; i < len(rest); i++ {
		if (rest[i] == "--harness" || rest[i] == "-H") && i+1 < len(rest) {
			i++
			hName = rest[i]
		} else {
			pos = append(pos, rest[i])
		}
	}
	ad, err := reg.Get(hName)
	if err != nil {
		return harnessErr(err)
	}
	switch sub {
	case "list", "ls":
		items, err := ad.ListPlugins()
		if err != nil {
			return harnessErr(err)
		}
		if items == nil {
			items = []harness.Plugin{}
		}
		if agentMode {
			return outOK(map[string]any{"harness": ad.ID(), "plugins": items}, "")
		}
		for _, p := range items {
			st := "disabled"
			if p.Enabled {
				st = "enabled"
			}
			fmt.Printf("%-18s  %-8s  %s\n", p.Name, st, p.Version)
		}
		return 0
	case "enable", "disable":
		if len(pos) < 1 {
			return outErr("usage", fmt.Sprintf("Usage: jh harness plugins %s <name>", sub))
		}
		en := (sub == "enable")
		if err := ad.SetPluginEnabled(pos[0], en); err != nil {
			return harnessErr(err)
		}
		return outOK(map[string]any{"plugin": pos[0], "enabled": en, "harness": ad.ID()}, fmt.Sprintf("Plugin %s %sd.", pos[0], sub))
	default:
		return outErr("unknown_command", fmt.Sprintf("Unknown plugins subcommand: %s", sub))
	}
}

func runHarnessSkills(reg *harness.Registry, args []string) int {
	var hName, cwd string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "list", "ls":
			continue
		case "--harness", "-H":
			if i+1 < len(args) {
				i++
				hName = args[i]
			}
		case "--cwd", "--folder":
			if i+1 < len(args) {
				i++
				cwd = args[i]
			}
		}
	}
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	ad, err := reg.Get(hName)
	if err != nil {
		return harnessErr(err)
	}
	items, err := ad.ListSkills(cwd)
	if err != nil {
		return harnessErr(err)
	}
	if items == nil {
		items = []harness.Skill{}
	}
	if agentMode {
		return outOK(map[string]any{"harness": ad.ID(), "cwd": cwd, "skills": items}, "")
	}
	for _, s := range items {
		fmt.Printf("%-26s  %-10s  %s\n", s.Name, s.Scope, s.Path)
	}
	return 0
}

func runHarnessRules(reg *harness.Registry, args []string) int {
	var hName, cwd string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "list", "ls":
			continue
		case "--harness", "-H":
			if i+1 < len(args) {
				i++
				hName = args[i]
			}
		case "--cwd", "--folder":
			if i+1 < len(args) {
				i++
				cwd = args[i]
			}
		}
	}
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	ad, err := reg.Get(hName)
	if err != nil {
		return harnessErr(err)
	}
	items, err := ad.ListRules(cwd)
	if err != nil {
		return harnessErr(err)
	}
	if items == nil {
		items = []harness.Rule{}
	}
	if agentMode {
		return outOK(map[string]any{"harness": ad.ID(), "cwd": cwd, "rules": items}, "")
	}
	for _, r := range items {
		fmt.Printf("%-22s  %-10s  %-14s  %s\n", r.Name, r.Scope, r.Trigger, r.Path)
	}
	return 0
}

func runHarnessMCP(reg *harness.Registry, args []string) int {
	if len(args) == 0 {
		args = []string{"list"}
	}
	sub := args[0]
	rest := args[1:]
	if sub == "register" || sub == "unregister" {
		return runHarnessMCPRegister(reg, sub, rest)
	}
	var hName string
	var pos []string
	for i := 0; i < len(rest); i++ {
		if (rest[i] == "--harness" || rest[i] == "-H") && i+1 < len(rest) {
			i++
			hName = rest[i]
		} else {
			pos = append(pos, rest[i])
		}
	}
	ad, err := reg.Get(hName)
	if err != nil {
		return harnessErr(err)
	}
	switch sub {
	case "list", "ls":
		items, err := ad.ListMCP()
		if err != nil {
			return harnessErr(err)
		}
		if items == nil {
			items = []harness.MCPServer{}
		}
		if agentMode {
			return outOK(map[string]any{"harness": ad.ID(), "mcp": items}, "")
		}
		for _, m := range items {
			st := "disabled"
			if m.Enabled {
				st = "enabled"
			}
			fmt.Printf("%-18s  %-6s  %-8s  %s\n", m.Name, m.Type, st, m.Command+m.URL)
		}
		return 0
	case "enable", "disable":
		if len(pos) < 1 {
			return outErr("usage", fmt.Sprintf("Usage: jh harness mcp %s <name>", sub))
		}
		en := (sub == "enable")
		if err := ad.SetMCPEnabled(pos[0], en); err != nil {
			return harnessErr(err)
		}
		return outOK(map[string]any{"mcp": pos[0], "enabled": en, "harness": ad.ID()}, fmt.Sprintf("MCP server %s %sd.", pos[0], sub))
	default:
		return outErr("unknown_command", fmt.Sprintf("Unknown mcp subcommand: %s", sub))
	}
}

func runHarnessPolicy(reg *harness.Registry, args []string) int {
	if len(args) == 0 {
		args = []string{"get"}
	}
	sub := args[0]
	rest := args[1:]
	var hName string
	var pos []string
	for i := 0; i < len(rest); i++ {
		if (rest[i] == "--harness" || rest[i] == "-H") && i+1 < len(rest) {
			i++
			hName = rest[i]
		} else {
			pos = append(pos, rest[i])
		}
	}
	ad, err := reg.Get(hName)
	if err != nil {
		return harnessErr(err)
	}
	switch sub {
	case "get":
		pol, err := ad.GetPolicy()
		if err != nil {
			return harnessErr(err)
		}
		return outOK(pol, fmt.Sprintf("harness=%s model=%s preset=%s sandbox=%v", pol.Harness, pol.DefaultModel, pol.PermissionPreset, pol.SandboxEnabled))
	case "set":
		if len(pos) < 2 {
			return outErr("usage", "Usage: jh harness policy set <key> <value> [--harness H]")
		}
		pol, err := ad.SetPolicy(pos[0], pos[1])
		if err != nil {
			return harnessErr(err)
		}
		return outOK(pol, fmt.Sprintf("Updated %s.%s = %s", pol.Harness, pos[0], pos[1]))
	default:
		return outErr("unknown_command", fmt.Sprintf("Unknown policy subcommand: %s", sub))
	}
}

func printHarnessHelp() {
	fmt.Println(`jh harness — Harness-agnostic agent adapter layer (full adapters: Antigravity, Claude, Codex, OpenCode; detection stubs: Pi, Cursor Agent, Kimi Code, Qwen Code)

Usage:
  jh [--agent] harness list [--all]
  jh [--agent] harness models [--harness H] [--refresh]
  jh [--agent] harness launch-cmd [--harness H] [--model M] [--mode auto|plan|accept-edits] [--effort E] [--sandbox] [--prompt P] [--cwd DIR]
  jh [--agent] harness conversations list [--harness H|all] [--project P] [--folder DIR] [--query Q] [--include-archived] [--limit N]
  jh [--agent] harness conversations get <id> [--harness H]
  jh [--agent] harness conversations update <id> [--title T] [--pin|--unpin] [--archive|--unarchive] [--star|--unstar]
  jh [--agent] harness conversations delete <id> [--harness H]
  jh [--agent] harness conversations resume-cmd <id> [--harness H] [--model M]
  jh [--agent] harness artifacts <list|read> <conv-id> [rel-path] [--harness H]
  jh [--agent] harness subagents [conv-id] [--folder DIR] [--project P] [--harness H]
  jh [--agent] harness subagents messages <conv-id> [target-id] [--harness H]
  jh [--agent] harness files <conv-id> [--harness H]
  jh [--agent] harness status [--conv ID | --folder DIR | --project P] [--harness H]
  jh [--agent] harness customizations [--harness H] [--cwd DIR]
  jh [--agent] harness plugins <list|enable|disable> [name] [--harness H]
  jh [--agent] harness skills list [--cwd DIR] [--harness H]
  jh [--agent] harness rules list [--cwd DIR] [--harness H]
  jh [--agent] harness mcp <list|enable|disable|register|unregister> [name] [--harness H | --all] [--dry-run]
      (manages external harness MCP configs; to run the Herdr stdio MCP server itself, use 'jh mcp')
  jh [--agent] harness policy <get|set <key> <value>> [--harness H]`)
}
