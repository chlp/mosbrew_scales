package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const defaultHTTPPort = 8844

// Config хранится в config.txt рядом с exe: три строки — COM-порт, BAUD RATE, HTTP-порт.
type Config struct {
	Port     string
	BaudRate int
	HTTPPort int
}

var BaudRates = []string{"1200", "2400", "4800", "9600", "19200", "38400", "57600", "115200"}

var configSanitizer = regexp.MustCompile("[^/._a-zA-Z0-9]+")

func configPath() string {
	ex, err := os.Executable()
	if err != nil {
		return "config.txt"
	}
	return filepath.Join(filepath.Dir(ex), "config.txt")
}

func clean(s string) string {
	return configSanitizer.ReplaceAllString(s, "")
}

func LoadConfig(fileName string) (Config, error) {
	dat, err := os.ReadFile(fileName)
	if err != nil {
		return Config{}, err
	}
	lines := strings.Split(string(dat), "\n")
	if len(lines) < 3 {
		return Config{}, fmt.Errorf("конфиг %v должен содержать 3 строки", fileName)
	}
	return ParseConfig(lines[0], lines[1], lines[2])
}

func ParseConfig(port, baud, httpPort string) (Config, error) {
	cfg := Config{Port: clean(port)}
	var err error
	if cfg.BaudRate, err = strconv.Atoi(clean(baud)); err != nil || cfg.BaudRate <= 0 {
		return cfg, fmt.Errorf("недопустимый BAUD RATE: %q", baud)
	}
	if cfg.HTTPPort, err = strconv.Atoi(clean(httpPort)); err != nil || cfg.HTTPPort <= 0 || cfg.HTTPPort > 65535 {
		return cfg, fmt.Errorf("недопустимый HTTP PORT: %q", httpPort)
	}
	return cfg, nil
}

func SaveConfig(fileName string, cfg Config) error {
	data := fmt.Sprintf("%v\r\n%v\r\n%v", cfg.Port, cfg.BaudRate, cfg.HTTPPort)
	return os.WriteFile(fileName, []byte(data), 0644)
}
