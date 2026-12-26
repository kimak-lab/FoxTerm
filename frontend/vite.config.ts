import adapter from '@sveltejs/adapter-static';
import { sveltekit } from '@sveltejs/kit/vite';
import tailwindcss from '@tailwindcss/vite';
import { defineConfig, loadEnv } from 'vite';

export default defineConfig(({ command, mode }) => {
	// wails3 dev names the port of Vite in this variable, as in Taskfile.yml.
	const port = Number(loadEnv(mode, '.', 'WAILS_').WAILS_VITE_PORT) || 9245;
	return {
		server: { host: '127.0.0.1', strictPort: true, fs: { allow: ['bindings', '../build/logo.svg'] } },
		plugins: [
			tailwindcss(),
			sveltekit({
				compilerOptions: { runes: ({ filename }) => (filename.includes('node_modules') ? undefined : true) },
				// The Content Security Policy. The page can type into terminals, so it only runs its own
				// scripts. SvelteKit writes the policy into index.html, with the hash of its inline script.
				// csp_test.go expects exactly these directives: change both.
				csp: {
					mode: 'hash',
					directives: {
						'default-src': ['self'],
						'script-src': ['self'],
						// xterm.js makes style elements and sets style attributes.
						'style-src': ['self', 'unsafe-inline'],
						// Vite puts small images, such as the logo of the app, into the page as data URLs.
						'img-src': ['self', 'data:'],
						// In development, Vite reloads the page over a WebSocket on its own port.
						'connect-src': command === 'serve' ? ['self', `ws://localhost:${port}`] : ['self'],
						'frame-src': ['none'],
						'object-src': ['none'],
						'base-uri': ['none'],
						'form-action': ['none']
					}
				},
				// SPA: main.go embeds frontend/dist into the binary.
				adapter: adapter({ pages: 'dist', assets: 'dist', fallback: 'index.html' })
			})
		]
	};
});
