import type { ITheme } from '@xterm/xterm';

// The background and foreground must match the ones in internal/infra/emulator/emulator.go.
export const darkTheme: ITheme = {
	background: '#0a0a0a',
	foreground: '#dfe1e7',
	cursor: '#e8a15c',
	cursorAccent: '#0a0a0a',
	selectionBackground: '#3b4252',
	black: '#2a2e37',
	red: '#ec7279',
	green: '#8fc67f',
	yellow: '#e3b868',
	blue: '#7aa7e9',
	magenta: '#c495df',
	cyan: '#6dc1c4',
	white: '#cfd2da',
	brightBlack: '#79808f',
	brightRed: '#f58f95',
	brightGreen: '#a8d99a',
	brightYellow: '#f1cc85',
	brightBlue: '#9bc0f5',
	brightMagenta: '#d7b0ee',
	brightCyan: '#8ed7da',
	brightWhite: '#f5f6f8'
};

export const lightTheme: ITheme = {
	background: '#ffffff',
	foreground: '#24292f',
	cursor: '#b45309',
	cursorAccent: '#ffffff',
	selectionBackground: '#b6d7ff',
	black: '#24292f',
	red: '#cf222e',
	green: '#116329',
	yellow: '#7d4e00',
	blue: '#0969da',
	magenta: '#8250df',
	cyan: '#1b7c83',
	white: '#6e7781',
	brightBlack: '#57606a',
	brightRed: '#a40e26',
	brightGreen: '#1a7f37',
	brightYellow: '#633c01',
	brightBlue: '#0550ae',
	brightMagenta: '#6639ba',
	brightCyan: '#3192aa',
	brightWhite: '#8c959f'
};

/** The CSS font list for a font from the settings. */
export const fontFamily = (font: string) =>
	`${font ? `"${font}", ` : ''}"JetBrains Mono", "Ubuntu Mono", "DejaVu Sans Mono", Menlo, "Cascadia Mono", Consolas, monospace`;
