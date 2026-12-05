package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/duinch-ai/agent-runtime/core"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// Version is overridden at build time via -ldflags "-X main.Version=...".
var Version = "0.1.0"

func main() {
	home, _ := os.UserHomeDir()
	defaultData := filepath.Join(home, ".agent-runtime-go")
	dataDir := flag.String("data", defaultData, "Data directory for runtime settings, profiles, and session state")
	lang := flag.String("lang", "en", "UI language: en or vi")
	flag.Parse()

	svc := core.New(core.HostConfig{
		AppID:         "agent-runtime-native-ui",
		AppName:       "Agent Runtime Manager",
		AppVersion:    Version,
		DataDirectory: *dataDir,
	})
	if err := svc.Init(); err != nil {
		log.Fatalf("init service: %v", err)
	}
	defer svc.Close(context.Background())

	a := app.NewWithID("app.duinch.agent-runtime-manager")
	a.Settings().SetTheme(theme.DarkTheme())
	w := a.NewWindow("Agent Runtime Manager")
	w.Resize(fyne.NewSize(860, 680))

	if desk, ok := a.(desktop.App); ok {
		menu := fyne.NewMenu("Agent Runtime Manager",
			fyne.NewMenuItem("Open", func() {
				w.Show()
				w.RequestFocus()
			}),
			fyne.NewMenuItemSeparator(),
			fyne.NewMenuItem("Quit", func() {
				a.Quit()
			}),
		)
		desk.SetSystemTrayMenu(menu)
		w.SetCloseIntercept(func() {
			w.Hide()
		})
	}

	uiApp := &nativeUI{
		app:  a,
		win:  w,
		svc:  svc,
		lang: strings.ToLower(strings.TrimSpace(*lang)),
	}
	if uiApp.lang != "vi" {
		uiApp.lang = "en"
	}
	uiApp.renderList(false)
	w.ShowAndRun()
}

type nativeUI struct {
	app        fyne.App
	win        fyne.Window
	svc        *core.Service
	lang       string
	mu         sync.Mutex
	runtimes   []core.RuntimeStatus
	selectedID core.RuntimeID
}

func (u *nativeUI) tr(en, vi string) string {
	if u.lang == "vi" {
		return vi
	}
	return en
}

func (u *nativeUI) toggleLang() {
	if u.lang == "vi" {
		u.lang = "en"
	} else {
		u.lang = "vi"
	}
	if u.selectedID != "" {
		u.renderDetail(u.selectedID)
	} else {
		u.renderList(false)
	}
}

func (u *nativeUI) loadRuntimes(recheck bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	list, err := u.svc.ListRuntimes(ctx, recheck)
	if err != nil {
		return
	}
	sort.SliceStable(list, func(i, j int) bool {
		ri, rj := availabilityRank(list[i]), availabilityRank(list[j])
		if ri != rj {
			return ri < rj
		}
		return strings.ToLower(list[i].Name) < strings.ToLower(list[j].Name)
	})
	u.mu.Lock()
	u.runtimes = list
	u.mu.Unlock()
}

func availabilityRank(rt core.RuntimeStatus) int {
	if !rt.Installed {
		return 2
	}
	for _, d := range rt.Diagnostics {
		if d.Code == "runtime-incompatible" {
			return 1
		}
	}
	return 0
}

func (u *nativeUI) findRuntime(id core.RuntimeID) (core.RuntimeStatus, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, rt := range u.runtimes {
		if rt.ID == id {
			return rt, true
		}
	}
	return core.RuntimeStatus{}, false
}

func (u *nativeUI) renderList(recheck bool) {
	u.selectedID = ""
	statusLabel := widget.NewLabel(u.tr("Scanning installed agent runtimes…", "Đang quét các agent runtime đã cài…"))
	listBox := container.NewVBox(statusLabel)

	langBtn := widget.NewButton(strings.ToUpper(u.lang), func() {
		u.toggleLang()
	})
	refreshBtn := widget.NewButtonWithIcon(u.tr("Recheck", "Kiểm tra lại"), theme.ViewRefreshIcon(), func() {
		u.renderList(true)
	})

	header := container.NewHBox(
		widget.NewLabelWithStyle(u.tr("Local Agent Runtimes", "Quản lý Agent Runtime"), fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		layout.NewSpacer(),
		langBtn,
		refreshBtn,
	)

	u.win.SetContent(container.NewBorder(
		container.NewPadded(header),
		nil, nil, nil,
		container.NewVScroll(container.NewPadded(listBox)),
	))

	go func() {
		u.loadRuntimes(recheck)
		u.mu.Lock()
		items := append([]core.RuntimeStatus(nil), u.runtimes...)
		u.mu.Unlock()

		fyne.Do(func() {
			listBox.RemoveAll()
			if len(items) == 0 {
				listBox.Add(widget.NewLabel("No agent runtimes found."))
				return
			}
			for _, rt := range items {
				r := rt
				sub := "Not installed"
				if r.Installed {
					sub = "v" + r.Version
					if r.Auth.Account != "" {
						sub += "  ·  " + r.Auth.Account
					}
					if len(r.Limits) > 0 {
						var limParts []string
						for i, l := range r.Limits {
							if i >= 2 {
								break
							}
							limParts = append(limParts, fmt.Sprintf("%s: %.0f%%", l.Label, l.UsedPercent))
						}
						sub += "  ·  " + strings.Join(limParts, " | ")
					}
				}
				title := widget.NewLabelWithStyle(r.Name, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
				subLbl := widget.NewLabel(sub)
				openBtn := widget.NewButton("Open", func() {
					u.renderDetail(r.ID)
				})
				row := container.NewHBox(
					container.NewVBox(title, subLbl),
					layout.NewSpacer(),
					openBtn,
				)
				listBox.Add(row)
				listBox.Add(widget.NewSeparator())
			}
		})
	}()
}

func (u *nativeUI) renderDetail(id core.RuntimeID) {
	u.selectedID = id
	rt, ok := u.findRuntime(id)
	if !ok {
		u.renderList(false)
		return
	}

	backBtn := widget.NewButtonWithIcon(u.tr("Local Agent Runtimes", "Quản lý Agent Runtime"), theme.NavigateBackIcon(), func() {
		u.renderList(false)
	})
	langBtn := widget.NewButton(strings.ToUpper(u.lang), func() {
		u.toggleLang()
	})
	recheckBtn := widget.NewButtonWithIcon(u.tr("Recheck", "Kiểm tra lại"), theme.ViewRefreshIcon(), func() {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			_, _ = u.svc.Status(ctx, id, true)
			cancel()
			u.loadRuntimes(false)
			fyne.Do(func() {
				u.renderDetail(id)
			})
		}()
	})

	topBar := container.NewVBox(
		container.NewHBox(backBtn, layout.NewSpacer(), langBtn, recheckBtn),
		widget.NewLabelWithStyle(rt.Name, fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
	)

	// Tab 1: Overview
	overviewBox := u.buildOverviewTab(rt)

	// Tab 2: Accounts (List account + History)
	accountsBox := u.buildAccountsTab(rt)

	// Tab 3: Models
	modelsBox := u.buildModelsTab(rt)

	tabs := container.NewAppTabs(
		container.NewTabItem(u.tr("Overview", "Tổng quan"), container.NewVScroll(container.NewPadded(overviewBox))),
		container.NewTabItem(u.tr("Accounts", "Tài khoản"), container.NewVScroll(container.NewPadded(accountsBox))),
		container.NewTabItem("Models", container.NewVScroll(container.NewPadded(modelsBox))),
	)

	u.win.SetContent(container.NewBorder(
		container.NewPadded(topBar),
		nil, nil, nil,
		tabs,
	))
}

func (u *nativeUI) buildOverviewTab(rt core.RuntimeStatus) fyne.CanvasObject {
	statusText := "Not installed"
	if rt.Installed {
		statusText = "Installed"
	}
	accountText := string(rt.Auth.Status)
	if rt.Auth.Account != "" {
		plan := ""
		if rt.Auth.Billing != "" && rt.Auth.Billing != "unknown" {
			plan = " · " + string(rt.Auth.Billing)
		}
		accountText = fmt.Sprintf("%s · %s%s", rt.Auth.Account, rt.Auth.Status, plan)
	}

	form := container.NewVBox(
		widget.NewLabelWithStyle("Status: "+statusText, fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		widget.NewLabel("Account: "+accountText),
	)

	if len(rt.Limits) > 0 {
		form.Add(widget.NewSeparator())
		for _, l := range rt.Limits {
			bar := widget.NewProgressBar()
			bar.SetValue(l.UsedPercent / 100.0)
			resetStr := ""
			if l.ResetsAt > 0 {
				resetStr = " · resets " + time.Unix(l.ResetsAt, 0).Format("Jan 2, 03:04 PM")
			}
			lbl := widget.NewLabel(fmt.Sprintf("%s (%.0f%%%s)", l.Label, l.UsedPercent, resetStr))
			form.Add(container.NewVBox(lbl, bar))
		}
	}

	moreContent := container.NewVBox(
		widget.NewLabel("Version: "+rt.Version),
		widget.NewLabel("Binary path: "+rt.BinaryPath),
	)
	form.Add(widget.NewAccordion(widget.NewAccordionItem("More", moreContent)))
	return form
}

func (u *nativeUI) buildAccountsTab(rt core.RuntimeStatus) fyne.CanvasObject {
	listBox := container.NewVBox()
	historyBox := container.NewVBox()

	smartSortCheck := widget.NewCheck(u.tr("Smart sort", "Tự sắp xếp"), nil)
	smartSortCheck.Checked = u.svc.Profiles.SmartSortEnabled(rt.ID)
	autoSwitchCheck := widget.NewCheck(u.tr("Auto switch", "Tự chuyển acc"), nil)
	autoSwitchCheck.Checked = u.svc.Profiles.AutoSwitchEnabled(rt.ID)

	var reloadAccounts func(refresh bool)

	smartSortCheck.OnChanged = func(checked bool) {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			_, _ = u.svc.SetSmartSort(ctx, rt.ID, checked)
			cancel()
			fyne.Do(func() { reloadAccounts(false) })
		}()
	}

	autoSwitchCheck.OnChanged = func(checked bool) {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			_, _ = u.svc.SetAutoSwitch(ctx, rt.ID, checked)
			cancel()
			fyne.Do(func() { reloadAccounts(false) })
		}()
	}

	addBtn := widget.NewButtonWithIcon("Add", theme.ContentAddIcon(), func() {
		entry := widget.NewEntry()
		entry.SetPlaceHolder("Account label or email")
		dialog.ShowForm("Add account", "Add", "Cancel", []*widget.FormItem{
			widget.NewFormItem("Account", entry),
		}, func(ok bool) {
			if !ok || strings.TrimSpace(entry.Text) == "" {
				return
			}
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				_, _ = u.svc.CreateProfile(ctx, rt.ID, core.CreateProfileReq{Label: strings.TrimSpace(entry.Text)})
				cancel()
				fyne.Do(func() { reloadAccounts(false) })
			}()
		}, u.win)
	})

	reloadAccounts = func(refresh bool) {
		go func() {
			if refresh {
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				u.svc.ProbeAllProfileLimits(ctx, rt.ID)
				cancel()
			}
			profiles := u.svc.ListProfiles(rt.ID)
			activeID := u.svc.Profiles.ActiveProfileID(rt.ID)
			history := u.svc.LoginHistory(rt.ID, 30)

			fyne.Do(func() {
				listBox.RemoveAll()
				for idx, p := range profiles {
					prof := p
					isActive := prof.ID == activeID
					titleStr := prof.Label
					if autoSwitchCheck.Checked {
						titleStr = fmt.Sprintf("#%d  %s", idx+1, prof.Label)
					}
					titleLbl := widget.NewLabelWithStyle(titleStr, fyne.TextAlignLeading, fyne.TextStyle{Bold: isActive})

					var meta []string
					if prof.Billing != "" && prof.Billing != "unknown" {
						meta = append(meta, string(prof.Billing))
					}
					if prof.LastUsedAt != "" {
						if ts, err := time.Parse(time.RFC3339, prof.LastUsedAt); err == nil {
							meta = append(meta, "Last active "+ts.Local().Format("Jan 2, 03:04 PM"))
						}
					}

					leftCol := container.NewVBox(titleLbl)
					if len(meta) > 0 {
						leftCol.Add(widget.NewLabel(strings.Join(meta, " · ")))
					}
					for i, l := range prof.Limits {
						if i >= 2 {
							break
						}
						resetStr := ""
						if l.ResetsAt > 0 {
							resetStr = " · resets " + time.Unix(l.ResetsAt, 0).Format("Jan 2, 03:04 PM")
						}
						leftCol.Add(widget.NewLabel(fmt.Sprintf("%s: %.0f%%%s", l.Label, l.UsedPercent, resetStr)))
					}

					var actionBtn fyne.CanvasObject
					if isActive {
						lbl := widget.NewLabelWithStyle("Active", fyne.TextAlignCenter, fyne.TextStyle{Bold: true})
						actionBtn = lbl
					} else if prof.AuthStatus == core.AuthSignedIn {
						actionBtn = widget.NewButton("Use", func() {
							go func() {
								ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
								_, _ = u.svc.SwitchProfile(ctx, rt.ID, prof.ID)
								cancel()
								u.loadRuntimes(false)
								fyne.Do(func() { reloadAccounts(false) })
							}()
						})
					} else {
						actionBtn = widget.NewLabel("Signed out")
					}

					listBox.Add(container.NewHBox(leftCol, layout.NewSpacer(), actionBtn))
					listBox.Add(widget.NewSeparator())
				}

				historyBox.RemoveAll()
				if len(history) == 0 {
					historyBox.Add(widget.NewLabel("No login history yet."))
				} else {
					for _, h := range history {
						tsStr := h.Timestamp
						if ts, err := time.Parse(time.RFC3339, h.Timestamp); err == nil {
							tsStr = ts.Local().Format("Jan 2, 03:04 PM")
						}
						historyBox.Add(container.NewHBox(
							widget.NewLabel(fmt.Sprintf("[%s] %s", h.Event, h.ProfileName)),
							layout.NewSpacer(),
							widget.NewLabel(tsStr),
						))
						historyBox.Add(widget.NewSeparator())
					}
				}
			})
		}()
	}

	reloadAccounts(true)

	subTabs := container.NewAppTabs(
		container.NewTabItem(u.tr("List account", "Danh sách"), listBox),
		container.NewTabItem(u.tr("History", "Lịch sử"), historyBox),
	)

	toolbar := container.NewHBox(
		layout.NewSpacer(),
		smartSortCheck,
		autoSwitchCheck,
		addBtn,
	)

	return container.NewVBox(toolbar, subTabs)
}

func (u *nativeUI) buildModelsTab(rt core.RuntimeStatus) fyne.CanvasObject {
	box := container.NewVBox(widget.NewLabel("Loading models…"))
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		models, err := u.svc.GetModels(ctx, rt.ID, false)
		cancel()
		fyne.Do(func() {
			box.RemoveAll()
			if err != nil {
				box.Add(widget.NewLabel("Error: " + err.Error()))
				return
			}
			if len(models) == 0 {
				box.Add(widget.NewLabel("No models available."))
				return
			}
			for _, m := range models {
				box.Add(container.NewHBox(
					widget.NewLabelWithStyle(m.Name, fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
					layout.NewSpacer(),
					widget.NewLabel(m.ID),
				))
				box.Add(widget.NewSeparator())
			}
		})
	}()
	return box
}
