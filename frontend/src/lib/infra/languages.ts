import { LanguageDescription } from '@codemirror/language';
import { languages } from '@codemirror/language-data';

/** Each language is only loaded when a file in it is opened. */
const known = [
	...languages,
	// There is no package for Svelte. Its files are close enough to HTML.
	LanguageDescription.of({
		name: 'Svelte',
		extensions: ['svelte'],
		load: () => languages.find((l) => l.name === 'HTML')!.load()
	})
];

/** The language of a file by its name, if it is one that can be highlighted. */
export function languageFor(path: string): LanguageDescription | null {
	const name = path.slice(path.lastIndexOf('/') + 1);
	return LanguageDescription.matchFilename(known, name) ?? LanguageDescription.matchFilename(known, name.toLowerCase());
}

/** The language that a block of code names, such as js or Python. */
export const languageNamed = (name: string): LanguageDescription | null => LanguageDescription.matchLanguageName(known, name, false);
