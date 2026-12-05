package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/duinch-ai/agent-runtime/pkg/service"
	"github.com/duinch-ai/agent-runtime/pkg/types"
)

func runUsage(args []string) {
	home, _ := os.UserHomeDir()
	defaultData := filepath.Join(home, ".agent-runtime-go")

	fs := flag.NewFlagSet("usage", flag.ExitOnError)
	dataDir := fs.String("data", defaultData, "Data directory")
	recheck := fs.Bool("recheck", true, "Probe live runtime usage")
	showAll := fs.Bool("all", false, "Show inactive runtimes as well")
	watch := fs.Bool("watch", false, "Continuously refresh every 60s")
	jsonOut := fs.Bool("json", false, "Output JSON")
	noColor := fs.Bool("no-color", os.Getenv("NO_COLOR") != "", "Disable ANSI colors")
	_ = fs.Parse(args)

	svc := service.NewAgentRuntimeService(types.AgentHostConfig{
		AppID:         "agent-runtime-sdk",
		AppName:       "Agent Runtime",
		AppVersion:    Version,
		DataDirectory: *dataDir,
	}, nil)
	if err := svc.Init(); err != nil {
		fmt.Fprintf(os.Stderr, "init error: %v\n", err)
		os.Exit(1)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = svc.Close(ctx)
	}()

	renderOnce := func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		runtimes, err := svc.ListRuntimes(ctx, *recheck)
		if err != nil {
			return err
		}

		filtered := make([]types.AgentRuntimeStatus, 0, len(runtimes))
		for _, rt := range runtimes {
			if *showAll || (rt.Installed && rt.Auth.Status == types.AuthSignedIn) {
				filtered = append(filtered, rt)
			}
		}

		if *jsonOut {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(filtered)
		}

		if *watch {
			fmt.Print("\033[H\033[2J")
		}
		printTerminalUsageFans(filtered, !*noColor)
		return nil
	}

	if err := renderOnce(); err != nil {
		fmt.Fprintf(os.Stderr, "usage error: %v\n", err)
		os.Exit(1)
	}
	if !*watch {
		return
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	ticker := time.NewTicker(60 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-sigCh:
			return
		case <-ticker.C:
			_ = renderOnce()
		}
	}
}

func printTerminalUsageFans(runtimes []types.AgentRuntimeStatus, colorEnabled bool) {
	now := time.Now().Unix()
	if len(runtimes) == 0 {
		fmt.Println("No active agent runtimes found.")
		return
	}

	for idx, rt := range runtimes {
		if idx > 0 {
			fmt.Println()
		}
		fanLines := renderASCIIFan(rt.Limits, now, colorEnabled)

		header := ansiBold(rt.Name, colorEnabled)
		if rt.Auth.Account != "" {
			header += " " + ansiMuted("("+rt.Auth.Account+")", colorEnabled)
		} else if rt.Auth.Status != types.AuthSignedIn {
			header += " " + ansiMuted("["+string(rt.Auth.Status)+"]", colorEnabled)
		}

		rows := []string{header}
		if len(rt.Limits) == 0 {
			rows = append(rows, ansiMuted("  --", colorEnabled))
		} else {
			for _, l := range rt.Limits {
				rows = append(rows, formatTerminalLimitRow(l, now, colorEnabled))
			}
		}

		maxLines := len(fanLines)
		if len(rows) > maxLines {
			maxLines = len(rows)
		}
		for i := 0; i < maxLines; i++ {
			left := "     "
			if i < len(fanLines) {
				left = fanLines[i]
			}
			right := ""
			if i < len(rows) {
				right = rows[i]
			}
			fmt.Printf(" %s  %s\n", left, right)
		}
	}
}

func renderASCIIFan(limits []types.AgentUsageLimit, now int64, colorEnabled bool) []string {
	var leftPct, rightPct float64
	hasLeft := len(limits) > 0
	hasRight := len(limits) > 1
	if hasLeft {
		leftPct = effectiveTermPct(limits[0], now)
	}
	if hasRight {
		rightPct = effectiveTermPct(limits[1], now)
	} else {
		rightPct = leftPct
	}

	leftSeg := fanQuarterGlyph(leftPct, true, colorEnabled)
	rightSeg := fanQuarterGlyph(rightPct, false, colorEnabled)
	topArc := ansiMuted("╭───╮", colorEnabled)
	if (hasLeft && leftPct >= 50) || (hasRight && rightPct >= 50) {
		topColor := math.Max(leftPct, rightPct)
		topArc = ansiTone("╭───╮", topColor, colorEnabled)
	}
	midLine := fmt.Sprintf("%s %s %s", leftSeg, ansiMuted("•", colorEnabled), rightSeg)
	botLine := ansiMuted("╰───╯", colorEnabled)
	return []string{topArc, midLine, botLine}
}

func fanQuarterGlyph(pct float64, isLeft bool, colorEnabled bool) string {
	ch := "╱"
	if !isLeft {
		ch = "╲"
	}
	if pct <= 0 {
		return ansiMuted(ch, colorEnabled)
	}
	return ansiTone(ch, pct, colorEnabled)
}

func formatTerminalLimitRow(l types.AgentUsageLimit, now int64, colorEnabled bool) string {
	pct := int(math.Round(effectiveTermPct(l, now)))
	label := strings.TrimSpace(l.Label)
	if label == "" {
		label = strings.TrimSpace(l.ID)
	}
	if label == "" {
		label = "Usage"
	}

	const barWidth = 10
	filled := int(math.Round(float64(pct) / 100.0 * barWidth))
	if filled < 0 {
		filled = 0
	} else if filled > barWidth {
		filled = barWidth
	}
	bar := ansiTone(strings.Repeat("█", filled), float64(pct), colorEnabled) +
		ansiMuted(strings.Repeat("░", barWidth-filled), colorEnabled)

	unavailable := pct == 0 && l.ResetsAt <= 0
	pctStr := fmt.Sprintf("%3d%%", pct)
	if unavailable {
		pctStr = "  --"
	} else {
		pctStr = ansiTone(pctStr, float64(pct), colorEnabled)
	}

	resetStr := ""
	if l.ResetsAt > now {
		resetStr = " " + ansiMuted("· resets "+time.Unix(l.ResetsAt, 0).Local().Format("2 Jan, 15:04"), colorEnabled)
	}
	return fmt.Sprintf("  %-11s [%s] %s%s", label, bar, pctStr, resetStr)
}

func effectiveTermPct(l types.AgentUsageLimit, now int64) float64 {
	if l.ResetsAt > 0 && l.ResetsAt <= now {
		return 0
	}
	if l.UsedPercent < 0 {
		return 0
	}
	if l.UsedPercent > 100 {
		return 100
	}
	return l.UsedPercent
}

func ansiTone(text string, pct float64, enabled bool) string {
	if !enabled {
		return text
	}
	switch {
	case pct >= 95:
		return "\033[38;5;203m" + text + "\033[0m" // soft red
	case pct >= 75:
		return "\033[38;5;214m" + text + "\033[0m" // amber
	default:
		return "\033[38;5;75m" + text + "\033[0m" // sky blue
	}
}

func ansiMuted(text string, enabled bool) string {
	if !enabled {
		return text
	}
	return "\033[38;5;244m" + text + "\033[0m"
}

func ansiBold(text string, enabled bool) string {
	if !enabled {
		return text
	}
	return "\033[1m" + text + "\033[0m"
}
