package settings

import (
	"context"
	"os/exec"
)

// 1024 is NSFixedPitchFontMask. It gives the names of styles, such as Menlo-Bold, not of families.
const fontScript = `
ObjC.import("AppKit");
const manager = $.NSFontManager.sharedFontManager;
const lines = ObjC.deepUnwrap(manager.availableFontFamilies).map((name) => "0|" + name);
for (const style of ObjC.deepUnwrap(manager.availableFontNamesWithTraits(1024))) {
	const font = $.NSFont.fontWithNameSize(style, 12);
	if (!font.isNil()) lines.push("100|" + ObjC.unwrap(font.familyName));
}
lines.join("\n");`

func installedFonts(ctx context.Context) (string, error) {
	out, err := exec.CommandContext(ctx, "/usr/bin/osascript", "-l", "JavaScript", "-e", fontScript).Output()
	return string(out), err
}
