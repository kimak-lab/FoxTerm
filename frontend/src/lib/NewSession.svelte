<script lang="ts">
	import { SessionService } from '../../bindings/ai-cli-interactive';
	import { errorText, sessions } from '#lib/sessions.svelte.ts';

	let { onclose }: { onclose: () => void } = $props();

	let name = $state('');
	let cwd = $state(sessions.current?.cwd ?? '');
	let model = $state('');
	let permissionMode = $state('manual');
	let error = $state('');
	let busy = $state(false);

	const toName = (path: string) =>
		(path.split('/').filter(Boolean).at(-1) ?? '')
			.toLowerCase()
			.replace(/[^a-z0-9]+/g, '-')
			.replace(/^-+/, '')
			.slice(0, 32)
			.replace(/-+$/, '');

	async function pick() {
		try {
			const folder = await SessionService.PickFolder(cwd);
			if (!folder) return;
			cwd = folder;
			name ||= toName(folder);
		} catch (e) {
			error = errorText(e);
		}
	}

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		error = '';
		try {
			await sessions.start({ name, cwd: cwd.trim(), model: model.trim(), permissionMode });
			onclose();
		} catch (e) {
			error = errorText(e);
		} finally {
			busy = false;
		}
	}
</script>

<dialog {@attach (node) => node.showModal()} {onclose} aria-labelledby="new-title">
	<form onsubmit={submit}>
		<h2 id="new-title">Sesi baru</h2>

		<label for="cwd">Folder kerja</label>
		<div class="row">
			<input id="cwd" bind:value={cwd} required spellcheck="false" placeholder="/home/anda/proyek" />
			<button type="button" onclick={pick}>Pilih…</button>
		</div>

		<label for="name">Nama</label>
		<input
			id="name"
			bind:value={name}
			required
			maxlength="32"
			pattern="[a-z0-9][a-z0-9\-]*"
			title="Huruf kecil, angka, dan tanda hubung"
			spellcheck="false"
			placeholder="proyek"
		/>

		<label for="model">Model <span>(opsional)</span></label>
		<input id="model" bind:value={model} spellcheck="false" placeholder="Bawaan Claude Code" />

		<label for="mode">Mode izin</label>
		<select id="mode" bind:value={permissionMode}>
			<option value="manual">Selalu tanya</option>
			<option value="acceptEdits">Terima edit file otomatis</option>
			<option value="plan">Rencana saja</option>
		</select>

		{#if error}<p class="error" role="alert">{error}</p>{/if}

		<div class="actions">
			<button type="button" onclick={onclose}>Batal</button>
			<button class="primary" disabled={busy}>Buka sesi</button>
		</div>
	</form>
</dialog>

<style>
	form {
		display: grid;
		gap: 6px;
		width: 420px;
	}
	label {
		margin-top: 10px;
	}
	label span {
		color: var(--muted);
	}
	.row {
		display: grid;
		grid-template-columns: 1fr auto;
		gap: 8px;
	}
</style>
