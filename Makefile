NAME    := go-mosbrew-scales
VERSION ?= $(shell git describe --tags --always)
LDFLAGS := -ldflags -H=windowsgui

.PHONY: build release clean resources

# Собирает exe для Windows (32 и 64 бит) в build/.
build:
	GOOS=windows GOARCH=386 go build $(LDFLAGS) -o build/$(NAME)-windows-386.exe .
	GOOS=windows GOARCH=amd64 go build $(LDFLAGS) -o build/$(NAME)-windows-amd64.exe .

# Пересобирает манифест и иконку после правок в winres/.
resources:
	go run github.com/tc-hib/go-winres@latest make --arch 386,amd64

# Создаёт GitHub-релиз с exe: make release VERSION=v2.0.0
release: build
	gh release create $(VERSION) build/$(NAME)-windows-386.exe build/$(NAME)-windows-amd64.exe \
		--title "Avto-Kontrol Scales $(VERSION)" --generate-notes

clean:
	rm -f build/*.exe
