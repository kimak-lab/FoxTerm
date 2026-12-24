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

else

INSTALL_DIR ?= $(HOME)/.local/bin

install: build
	install -D -m755 bin/foxterm "$$INSTALL_DIR/foxterm"

endif

export INSTALL_DIR

build:
	wails3 task build
