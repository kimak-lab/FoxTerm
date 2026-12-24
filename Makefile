# Builds the app from source and installs it for the current user, on the system it runs on:
#
#   make         build and install
#   make build   only build
#
# INSTALL_DIR changes where the app goes. The defaults are those of install.sh and install.ps1. A
# running app keeps using the old version until it is restarted.

.DEFAULT_GOAL := install
.PHONY: build install

ifeq ($(OS),Windows_NT)

SHELL := powershell.exe
.SHELLFLAGS := -NoProfile -ExecutionPolicy Bypass -Command
INSTALL_DIR ?= $(LOCALAPPDATA)\Programs\FoxTerm

# A program that is running can be renamed, but not replaced.
install: build
	$$ErrorActionPreference = 'Stop'; $$exe = Join-Path $$env:INSTALL_DIR 'foxterm.exe'; New-Item -ItemType Directory -Force $$env:INSTALL_DIR | Out-Null; Copy-Item -Force bin/foxterm.exe ($$exe + '.new'); if (Test-Path $$exe) { Move-Item $$exe ($$exe + '.old.' + [DateTime]::UtcNow.Ticks) }; Move-Item ($$exe + '.new') $$exe; Remove-Item ($$exe + '.old.*') -ErrorAction SilentlyContinue; Write-Host ('Installed ' + $$exe); exit 0

else ifeq ($(shell uname -s),Darwin)

INSTALL_DIR ?= $(HOME)/Applications

# The package task also makes bin/FoxTerm.app.
install:
	wails3 task package
	mkdir -p "$$INSTALL_DIR"
	rm -rf "$$INSTALL_DIR/.FoxTerm.new.app" "$$INSTALL_DIR/.FoxTerm.old.app"
	cp -R bin/FoxTerm.app "$$INSTALL_DIR/.FoxTerm.new.app"
	if [ -e "$$INSTALL_DIR/FoxTerm.app" ]; then mv "$$INSTALL_DIR/FoxTerm.app" "$$INSTALL_DIR/.FoxTerm.old.app"; fi
	mv "$$INSTALL_DIR/.FoxTerm.new.app" "$$INSTALL_DIR/FoxTerm.app"
	rm -rf "$$INSTALL_DIR/.FoxTerm.old.app"

else

INSTALL_DIR ?= $(HOME)/.local/bin

install: build
	install -D -m755 bin/foxterm "$$INSTALL_DIR/foxterm"

endif

export INSTALL_DIR

build:
	wails3 task build
