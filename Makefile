# Raut — сборка и проверка. Требуется Go 1.26+ и Python 3.9+.
VERSION ?= 0.1.0
GO      ?= go

.PHONY: build build-linux build-windows package test vet fmt run e2e vendor clean

## Сборка linux-бинарника (для локальной проверки)
build: build-linux

build-linux:
	$(GO) build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o dist/raut-linux ./client

## Главная цель: кросс-компиляция raut.exe для Windows + zip-пакет
build-windows:
	python3 scripts/build_windows.py --version $(VERSION) --zip

package: build-windows

## Тесты (включая сквозной сценарий с двумя WebSocket-клиентами)
test:
	$(GO) test ./... -count=1

vet:
	$(GO) vet ./...

fmt:
	gofmt -l -w server client

## Запуск локального сервера без открытия браузера
run: build-linux
	./dist/raut-linux --no-browser

## Живая сквозная проверка (сервер должен быть запущен: make run)
e2e:
	python3 scripts/e2e_check.py --server http://127.0.0.1:8330

## Обновить vendor/ (зависимости только с github.com)
vendor:
	$(GO) mod tidy && $(GO) mod vendor

clean:
	rm -rf dist
