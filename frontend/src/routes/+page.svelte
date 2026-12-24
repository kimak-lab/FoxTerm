<script lang="ts">
	import NewSession from '#lib/NewSession.svelte';
	import { errorText, sessions, Status, statusLabel } from '#lib/sessions.svelte.ts';
	import { openTerminal } from '#lib/terminal.ts';

	let creating = $state(false);
	let closing = $state<string>();
	let closeError = $state('');

	const current = $derived(sessions.current);
	const id = $derived(current?.id);
	const needsYou = (s: Status) => s === Status.Permission || s === Status.Question;

	$effect(() => sessions.connect());

	async function stop(name: string) {
		closeError = '';
		try {
			await sessions.stop(name);
			closing = undefined;
		} catch (e) {
			closeError = errorText(e);
		}
	}
</script>

<div class="app">
	<nav aria-label="Sesi">
		<header>
			<h1>Sesi</h1>
			<button onclick={() => (creating = true)}>Sesi baru</button>
		</header>
		<ul>
			{#each sessions.list as s (s.id)}
				<li>
					<button class="session" aria-current={s.id === id} onclick={() => sessions.select(s.id)}>
						<span class="name">{s.name}</span>
						<span class="status {s.status}">{statusLabel[s.status]}</span>
						<span class="cwd" title={s.cwd}>{s.cwd.split('/').at(-1) || '/'}</span>
					</button>
				</li>
			{/each}
		</ul>
	</nav>

	<main>
		{#if current}
			<header>
				<h2>{current.name}</h2>
				<span class="path" title={current.cwd}>{current.cwd}</span>
				<button onclick={() => (closing = current.name)}>Tutup sesi</button>
			</header>
			{#if needsYou(current.status)}
				<p class="notice" role="status">
					{current.status === Status.Permission ? 'Claude menunggu izin Anda' : 'Claude bertanya'}{#if current.status === Status.Permission && current.waiting?.length}:
						<code>{current.waiting.join(' · ')}</code>{/if}. Jawab di terminal.
				</p>
			{:else if current.status === Status.Ended}
				<p class="notice ended" role="status">
					Sesi berakhir.{#if current.sessionId}
						Lanjutkan dengan <code>claude --resume {current.sessionId}</code>{/if}
				</p>
			{:else if current.error}
				<p class="notice error" role="alert">{current.error}</p>
			{/if}
			{#key id}
				<div class="terminal" {@attach (node) => openTerminal(node, id!)}></div>
			{/key}
		{:else}
			<div class="empty">
				<h2>Belum ada sesi</h2>
				<p>Buka sesi di sini, atau minta agent Anda membukanya lewat MCP.</p>
				<button class="primary" onclick={() => (creating = true)}>Sesi baru</button>
			</div>
		{/if}
	</main>
</div>

{#if creating}<NewSession onclose={() => (creating = false)} />{/if}

{#if closing}
	<dialog {@attach (node) => node.showModal()} onclose={() => (closing = undefined)} aria-labelledby="close-title">
		<h2 id="close-title">Tutup sesi {closing}?</h2>
		<p>Proses Claude dihentikan. Percakapannya tetap bisa dibuka lagi dengan <code>claude --resume</code>.</p>
		{#if closeError}<p class="error" role="alert">{closeError}</p>{/if}
		<div class="actions">
			<button onclick={() => (closing = undefined)}>Batal</button>
			<button class="danger" onclick={() => stop(closing!)}>Tutup sesi</button>
		</div>
	</dialog>
{/if}

<style>
	.app {
		display: grid;
		grid-template-columns: 232px 1fr;
		height: 100vh;
	}
	header {
		display: flex;
		align-items: center;
		gap: 12px;
		height: 52px;
		padding: 0 12px 0 16px;
	}
	nav {
		display: flex;
		flex-direction: column;
		min-height: 0;
		background: var(--panel);
		border-right: 1px solid var(--line);
	}
	nav header {
		justify-content: space-between;
	}
	ul {
		flex: 1;
		overflow-y: auto;
		margin: 0;
		padding: 4px 8px;
		list-style: none;
	}
	.session {
		display: grid;
		grid-template-columns: 1fr auto;
		gap: 2px 8px;
		width: 100%;
		margin-bottom: 2px;
		padding: 8px 10px;
		border-color: transparent;
		background: none;
		text-align: left;
	}
	.session:hover {
		background: var(--raised);
	}
	.session[aria-current='true'] {
		background: var(--raised);
		border-color: var(--line);
	}
	.name,
	.cwd,
	.path {
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.name {
		font-weight: 600;
	}
	.cwd,
	.path {
		color: var(--muted);
		font-size: 13px;
	}
	.cwd {
		grid-column: 1 / -1;
	}
	.status {
		color: var(--muted);
		font-size: 13px;
	}
	.status.working {
		color: var(--info);
	}
	.status.idle {
		color: var(--ok);
	}
	.status.permission,
	.status.question {
		color: var(--accent);
		font-weight: 600;
	}
	main {
		display: flex;
		flex-direction: column;
		min-width: 0;
		min-height: 0;
	}
	main header {
		border-bottom: 1px solid var(--line);
	}
	.path {
		flex: 1;
	}
	.notice {
		margin: 0;
		padding: 8px 16px;
		overflow-wrap: anywhere;
		background: var(--accent-soft);
		border-bottom: 1px solid var(--line);
	}
	.notice.ended {
		background: var(--panel);
	}
	.terminal {
		flex: 1;
		min-height: 0;
		margin: 8px 4px 8px 12px;
		overflow: hidden;
	}
	.empty {
		margin: auto;
		padding: 24px;
		text-align: center;
	}
	.empty p {
		margin: 8px 0 20px;
		color: var(--muted);
	}
</style>
