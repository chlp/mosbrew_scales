//go:build windows

package main

import (
	"fmt"
	"log"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lxn/walk"
	. "github.com/lxn/walk/declarative"
	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

const (
	windowTitle = "Avto-Kontrol Scales"
	mutexName   = "Global\\avto-kontrol-scales-single-instance"
	maxLogLines = 300
)

func main() {
	startHidden := slices.Contains(os.Args[1:], trayFlag)
	if !acquireSingleInstance() {
		if !startHidden {
			activateRunningInstance()
		}
		return
	}

	app := &App{scale: &Scale{}, startHidden: startHidden}
	if err := app.Run(); err != nil {
		walk.MsgBox(nil, windowTitle, err.Error(), walk.MsgBoxIconError)
		os.Exit(1)
	}
}

// acquireSingleInstance держит именованный mutex всё время работы процесса.
func acquireSingleInstance() bool {
	name, _ := windows.UTF16PtrFromString(mutexName)
	h, err := windows.CreateMutex(nil, false, name)
	if err == windows.ERROR_ALREADY_EXISTS {
		if h != 0 {
			windows.CloseHandle(h)
		}
		return false
	}
	return true // при прочих ошибках лучше запуститься, чем молча не работать
}

// activateRunningInstance показывает окно уже запущенной копии (оно может быть скрыто в трей).
func activateRunningInstance() {
	title, _ := windows.UTF16PtrFromString(windowTitle)
	for i := 0; i < 10; i++ {
		if hwnd := win.FindWindow(nil, title); hwnd != 0 {
			win.ShowWindow(hwnd, win.SW_SHOW)
			win.ShowWindow(hwnd, win.SW_RESTORE)
			win.SetForegroundWindow(hwnd)
			return
		}
		time.Sleep(300 * time.Millisecond) // первая копия могла ещё не создать окно
	}
}

type App struct {
	scale *Scale
	cfg   Config

	mw        *walk.MainWindow
	ni        *walk.NotifyIcon
	weightLbl *walk.Label
	statusLbl *walk.Label
	updLbl    *walk.Label
	portCB    *walk.ComboBox
	baudCB    *walk.ComboBox
	httpNE    *walk.NumberEdit
	autoCB    *walk.CheckBox
	logTE     *walk.TextEdit

	startHidden bool

	quitting bool
	logMu    sync.Mutex
	logLines []string
}

func (a *App) Run() error {
	cfg, cfgErr := LoadConfig(configPath())
	if cfgErr != nil {
		cfg = Config{BaudRate: 9600, HTTPPort: defaultHTTPPort}
	}
	a.cfg = cfg

	bigFont := Font{Family: "Segoe UI", PointSize: 48, Bold: true}
	err := MainWindow{
		AssignTo: &a.mw,
		Title:    windowTitle,
		// Без конфига окно нужно в любом случае: порт ещё не выбран.
		Visible: !a.startHidden || cfgErr != nil,
		MinSize: Size{Width: 420, Height: 480},
		Size:    Size{Width: 460, Height: 560},
		Layout:  VBox{},
		Children: []Widget{
			GroupBox{
				Title:  "Текущий вес",
				Layout: VBox{},
				Children: []Widget{
					Label{AssignTo: &a.weightLbl, Text: "—", Font: bigFont, TextAlignment: AlignCenter},
					Label{AssignTo: &a.updLbl, Text: "нет данных", TextAlignment: AlignCenter},
					Label{AssignTo: &a.statusLbl, Text: "", TextAlignment: AlignCenter},
				},
			},
			GroupBox{
				Title:  "Настройки",
				Layout: Grid{Columns: 3},
				Children: []Widget{
					Label{Text: "COM-порт:"},
					ComboBox{AssignTo: &a.portCB, Editable: true},
					PushButton{Text: "Обновить", OnClicked: a.refreshPorts},

					Label{Text: "BAUD RATE:"},
					ComboBox{AssignTo: &a.baudCB, Editable: true, Model: BaudRates, ColumnSpan: 2},

					Label{Text: "HTTP-порт:"},
					NumberEdit{AssignTo: &a.httpNE, Decimals: 0, MinValue: 1, MaxValue: 65535, ColumnSpan: 2},

					HSpacer{ColumnSpan: 2},
					PushButton{Text: "Применить", OnClicked: a.apply},

					CheckBox{
						AssignTo:   &a.autoCB,
						Text:       "Запускать при входе в Windows",
						ColumnSpan: 3,
						OnClicked:  a.toggleAutostart,
					},
				},
			},
			Label{Text: "Журнал:"},
			TextEdit{AssignTo: &a.logTE, ReadOnly: true, VScroll: true},
		},
	}.Create()
	if err != nil {
		return err
	}

	if icon, err := walk.NewIconFromResource("APP"); err == nil {
		a.mw.SetIcon(icon)
	}
	if err := a.setupTray(); err != nil {
		return err
	}
	defer a.ni.Dispose()

	// Крестик прячет окно в трей; выход — через меню иконки в трее.
	a.mw.Closing().Attach(func(canceled *bool, reason walk.CloseReason) {
		if !a.quitting {
			*canceled = true
			a.mw.Hide()
		}
	})

	log.SetFlags(log.Ldate | log.Ltime)
	log.SetOutput(a)

	a.scale.OnWeight = func(w int) {
		a.mw.Synchronize(func() { a.showWeight(w) })
	}
	a.scale.OnStatus = func(s string) {
		a.mw.Synchronize(func() { a.statusLbl.SetText(s) })
	}

	a.refreshPorts()
	a.portCB.SetText(cfg.Port)
	a.baudCB.SetText(strconv.Itoa(cfg.BaudRate))
	a.httpNE.SetValue(float64(cfg.HTTPPort))

	a.refreshAutostart()

	log.Println("Старт программы")
	if cfgErr != nil {
		log.Printf("Конфиг %v не прочитан (%v). Выберите COM-порт и нажмите «Применить».", configPath(), cfgErr)
		a.statusLbl.SetText("Выберите COM-порт и нажмите «Применить»")
	}
	go a.scale.Apply(cfg)

	stopWatch := make(chan struct{})
	defer close(stopWatch)
	go a.watchStale(stopWatch)

	a.mw.Run()
	a.scale.Stop()
	return nil
}

func (a *App) setupTray() error {
	ni, err := walk.NewNotifyIcon(a.mw)
	if err != nil {
		return err
	}
	a.ni = ni
	if icon, err := walk.NewIconFromResource("APP"); err == nil {
		ni.SetIcon(icon)
	} else {
		ni.SetIcon(walk.IconApplication())
	}
	ni.SetToolTip(windowTitle)
	ni.MouseDown().Attach(func(x, y int, button walk.MouseButton) {
		if button == walk.LeftButton {
			a.showWindow()
		}
	})

	open := walk.NewAction()
	open.SetText("Открыть")
	open.Triggered().Attach(a.showWindow)
	ni.ContextMenu().Actions().Add(open)

	ni.ContextMenu().Actions().Add(walk.NewSeparatorAction())

	exit := walk.NewAction()
	exit.SetText("Выход")
	exit.Triggered().Attach(func() {
		a.quitting = true
		a.mw.Close()
	})
	ni.ContextMenu().Actions().Add(exit)

	return ni.SetVisible(true)
}

func (a *App) showWindow() {
	a.mw.Show()
	win.ShowWindow(a.mw.Handle(), win.SW_RESTORE)
	win.SetForegroundWindow(a.mw.Handle())
}

func (a *App) showWeight(w int) {
	a.weightLbl.SetText(strconv.Itoa(w))
	a.updLbl.SetText("обновлено " + time.Now().Format("15:04:05"))
	a.ni.SetToolTip(fmt.Sprintf("%v: %v", windowTitle, w))
}

// watchStale убирает из окна и трея вес, который HTTP уже не отдаёт.
func (a *App) watchStale(stop <-chan struct{}) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	wasFresh := false
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
		}
		_, fresh := a.scale.Weight()
		if wasFresh && !fresh {
			log.Println("Нет свежих данных от весов, вес неизвестен")
			a.mw.Synchronize(func() {
				if _, ok := a.scale.Weight(); ok {
					return // данные успели вернуться
				}
				a.weightLbl.SetText("—")
				a.updLbl.SetText("нет свежих данных от весов")
				a.ni.SetToolTip(windowTitle + ": нет данных")
			})
		}
		wasFresh = fresh
	}
}

func (a *App) refreshPorts() {
	current := a.portCB.Text()
	ports := ListPorts()
	a.portCB.SetModel(ports)
	if current != "" {
		a.portCB.SetText(current)
	} else if len(ports) > 0 {
		a.portCB.SetCurrentIndex(0)
	}
	log.Printf("Найдены COM-порты: %v", strings.Join(ports, ", "))
}

func (a *App) refreshAutostart() {
	enabled, err := autostartEnabled()
	if err != nil {
		log.Printf("Не получается проверить автозапуск: %v", err)
	}
	a.autoCB.SetChecked(enabled)
}

// toggleAutostart действует сразу, без «Применить».
func (a *App) toggleAutostart() {
	enabled := a.autoCB.Checked()
	if err := setAutostart(enabled); err != nil {
		log.Printf("Не получается изменить автозапуск: %v", err)
		walk.MsgBox(a.mw, windowTitle, "Не получается изменить автозапуск: "+err.Error(), walk.MsgBoxIconWarning)
	} else if enabled {
		log.Println("Автозапуск включён")
	} else {
		log.Println("Автозапуск выключен")
	}
	a.refreshAutostart()
}

func (a *App) apply() {
	cfg, err := ParseConfig(a.portCB.Text(), a.baudCB.Text(), strconv.Itoa(int(a.httpNE.Value())))
	if err == nil && cfg.Port == "" {
		err = fmt.Errorf("не выбран COM-порт")
	}
	if err != nil {
		walk.MsgBox(a.mw, windowTitle, err.Error(), walk.MsgBoxIconWarning)
		return
	}
	if err := SaveConfig(configPath(), cfg); err != nil {
		log.Printf("Не получается сохранить конфиг: %v", err)
	}
	a.cfg = cfg
	a.statusLbl.SetText("Подключаемся…")
	log.Printf("Применяем: COM PORT %v; BAUD RATE %v; HTTP PORT %v", cfg.Port, cfg.BaudRate, cfg.HTTPPort)
	go a.scale.Apply(cfg) // перезапуск ждёт закрытия порта, не блокируем UI
}

// Write принимает вывод log и показывает последние строки в окне.
func (a *App) Write(p []byte) (int, error) {
	line := strings.TrimRight(string(p), "\r\n")
	a.logMu.Lock()
	a.logLines = append(a.logLines, line)
	if len(a.logLines) > maxLogLines {
		a.logLines = a.logLines[len(a.logLines)-maxLogLines:]
	}
	text := strings.Join(a.logLines, "\r\n")
	a.logMu.Unlock()

	a.mw.Synchronize(func() {
		a.logTE.SetText(text)
		end := len(text) // EM_SETSEL обрежет до конца текста
		a.logTE.SetTextSelection(end, end)
		a.logTE.SendMessage(win.EM_SCROLLCARET, 0, 0)
	})
	return len(p), nil
}
