import adapter from '@sveltejs/adapter-static';
import { sveltekit } from '@sveltejs/kit/vite';
import tailwindcss from '@tailwindcss/vite';
import { defineConfig } from 'vite';

export default defineConfig({
	server: { host: '127.0.0.1', strictPort: true, fs: { allow: ['bindings'] } },
	plugins: [
		tailwindcss(),
		sveltekit({
			compilerOptions: { runes: ({ filename }) => (filename.includes('node_modules') ? undefined : true) },
			// SPA: main.go menyematkan frontend/dist ke dalam binary.
			adapter: adapter({ pages: 'dist', assets: 'dist', fallback: 'index.html' })
		})
	]
});
