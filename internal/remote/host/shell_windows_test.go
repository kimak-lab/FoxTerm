package host

const (
	flood    = "while (1) { '0123456789' }\r" // prints until Ctrl+C
	sayDone  = "echo ('do' + 'ne')\r"         // its output is not in the command
	anyShell = "SHELL="
)
