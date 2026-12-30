package settings

import "golang.org/x/sys/windows"

// systemLocale is the first of the display languages of the user, or "" if Windows does not tell.
func systemLocale() string {
	languages, err := windows.GetUserPreferredUILanguages(windows.MUI_LANGUAGE_NAME)
	if err != nil || len(languages) == 0 {
		return ""
	}
	return languages[0]
}
