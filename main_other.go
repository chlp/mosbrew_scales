//go:build !windows

package main

// Консольный режим для отладки на macOS/Linux (например, через socat).

import (
	"bufio"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strconv"
)

func main() {
	log.Println("Старт программы")
	path := configPath()
	cfg, err := LoadConfig(path)
	if err != nil {
		fmt.Printf("Не получается прочесть конфиг %v (%v). Создаем новый.\n", path, err)
		for _, p := range ListPorts() {
			fmt.Printf("Найден порт: %v\n", p)
		}
		reader := bufio.NewReader(os.Stdin)
		fmt.Print("Введите COM PORT (пример: COM7): ")
		port, _ := reader.ReadString('\n')
		fmt.Print("Введите BAUD RATE (пример: 38400, 9600): ")
		baud, _ := reader.ReadString('\n')
		cfg, err = ParseConfig(port, baud, strconv.Itoa(defaultHTTPPort))
		if err != nil {
			log.Fatal(err)
		}
		if err := SaveConfig(path, cfg); err != nil {
			log.Printf("Не получается сохранить конфиг: %v", err)
		}
	}

	scale := &Scale{}
	scale.Apply(cfg)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	<-sig
	scale.Stop()
}
