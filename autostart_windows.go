//go:build windows

package main

import (
	"errors"
	"os"
	"strings"

	"golang.org/x/sys/windows/registry"
)

const (
	trayFlag = "-tray" // запуск без показа окна

	autostartName = "Avto-Kontrol Scales"
	runKey        = `Software\Microsoft\Windows\CurrentVersion\Run`
	// Здесь Windows хранит отключение автозапуска через Диспетчер задач.
	approvedKey = `Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run`
)

func autostartCommand() (string, error) {
	ex, err := os.Executable()
	if err != nil {
		return "", err
	}
	return `"` + ex + `" ` + trayFlag, nil
}

// autostartEnabled сообщает, запустит ли Windows при входе именно этот exe.
func autostartEnabled() (bool, error) {
	want, err := autostartCommand()
	if err != nil {
		return false, err
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer k.Close()
	got, _, err := k.GetStringValue(autostartName)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return strings.EqualFold(got, want) && !autostartDisabledByUser(), nil
}

// autostartDisabledByUser: нечётный первый байт записи означает «отключено».
func autostartDisabledByUser() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, approvedKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	state, _, err := k.GetBinaryValue(autostartName)
	return err == nil && len(state) > 0 && state[0]&1 == 1
}

func setAutostart(enabled bool) error {
	// Снимаем и отключение из Диспетчера задач, иначе включение не подействует.
	if err := deleteValue(approvedKey, autostartName); err != nil {
		return err
	}
	if !enabled {
		return deleteValue(runKey, autostartName)
	}
	cmd, err := autostartCommand()
	if err != nil {
		return err
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetStringValue(autostartName, cmd)
}

func deleteValue(path, name string) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, path, registry.SET_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer k.Close()
	if err := k.DeleteValue(name); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}
