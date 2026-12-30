<script lang="ts">
	import PencilIcon from '@lucide/svelte/icons/pencil';
	import PlusIcon from '@lucide/svelte/icons/plus';
	import { Browser } from '#lib/infra/desktop.ts';
	import { onMount, tick } from 'svelte';
	import { RemoteComputersService, Connection } from '#lib/infra/backend.ts';
	import type { Port, Project } from '#lib/domain/types.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { parsePort, portRow, portURL, turnedOn } from '#lib/domain/ports.ts';
	import { errorText } from '#lib/domain/errors.ts';
	import { projects } from '#lib/state/projects.svelte.ts';
	import { t, tm } from '#lib/domain/i18n/index.ts';

	let { project, onclose }: { project: Project; onclose: () => void } = $props();

	const computer = $derived(projects.computerOf(project.id));
	const online = $derived(computer?.status === Connection.Online);
	const states = $derived(projects.portStates(project.id));

	/** The ports that the user has added. Which of them are on is in states. */
	let list = $state.raw<Port[]>();
	/** A new port, or another number here for the one with the number "of". */
	let form = $state<{ of?: number; remote: string; local: string }>();
	let formError = $state('');
	let error = $state('');
	let busy = $state(false);

	const rows = $derived(
		(list ?? []).map((port) => {
			const state = states.find((s) => s.remote === port.remote);
			return { remote: port.remote, state, ...portRow(port, state, online) };
		})
	);

	const load = async () => void (list = (await RemoteComputersService.Ports(project.id)) ?? []);

	onMount(() => void attempt(load));

	async function attempt(action: () => Promise<unknown>) {
		error = '';
		try {
			await action();
		} catch (e) {
			error = errorText(e);
		}
	}

	/** Keeps the keyboard in the dialog when the element with the focus is gone. */
	async function focus(id: string) {
		await tick();
		document.getElementById(id)?.focus();
	}

	const toggle = (remote: number, on: boolean) =>
		attempt(() => (on ? RemoteComputersService.TurnOffPort(project.id, remote) : RemoteComputersService.TurnOnPort(project.id, remote)));

	const remove = (remote: number) =>
		attempt(async () => {
			await RemoteComputersService.RemovePort(project.id, remote);
			// The button to add a port gets the focus, and it is not there while the form is.
			form = undefined;
			await load();
			await focus('port-add');
		});

	function edit(of?: number) {
		const local = list?.find((p) => p.remote === of)?.local;
		form = { of, remote: '', local: local ? String(local) : '' };
		formError = '';
		void focus(of ? 'port-local' : 'port-remote');
	}

	function cancel() {
		const of = form?.of;
		form = undefined;
		void focus(of ? `port-change-${of}` : 'port-add');
	}

	async function save(e: SubmitEvent) {
		e.preventDefault();
		if (!form) return;
		const of = form.of;
		const remote = of ?? parsePort(form.remote);
		const local = form.local.trim() ? parsePort(form.local) : 0;
		if (!remote || local === undefined) {
			formError = t('Enter a port number from 1 to 65535.');
			return;
		}
		const wasOn = turnedOn(states.find((s) => s.remote === remote));
		busy = true;
		formError = error = '';
		try {
			if (of === undefined) {
				await RemoteComputersService.AddPort(project.id, { remote, local });
				await load();
			} else {
				await RemoteComputersService.ChangePort(project.id, { remote, local });
				await load();
				// Another number turns a port off.
				if (wasOn && online) await RemoteComputersService.TurnOnPort(project.id, remote);
			}
			form = undefined;
			await focus(of === undefined ? `port-toggle-${remote}` : `port-change-${remote}`);
		} catch (e) {
			formError = errorText(e);
		} finally {
			busy = false;
		}
	}
</script>

<Dialog.Root open onOpenChange={(open) => !open && onclose()}>
	<Dialog.Content
		class="max-h-[calc(100svh-2rem)] overflow-y-auto sm:max-w-xl"
		onOpenAutoFocus={(e) => {
			e.preventDefault();
			document.getElementById('port-add')?.focus();
		}}
		onEscapeKeydown={(e) => {
			// First only out of the form.
			if (!form) return;
			e.preventDefault();
			cancel();
		}}
	>
		<Dialog.Header>
			<Dialog.Title class="pr-8 wrap-anywhere">{t('Ports of {name}', { name: `${project.name}${projects.on(project.id)}` })}</Dialog.Title>
		</Dialog.Header>
		{#if !online}
			<p class="rounded-lg bg-amber-500/10 px-3 py-2 text-xs" role="status">{t('{name} is not connected. Ports cannot be turned on until it is.', { name: computer?.name ?? '' })}</p>
		{/if}
		{#if rows.length}
			<div class="max-h-[50vh] overflow-auto">
				<table class="w-full text-left">
					<thead class="text-muted-foreground text-xs">
						<tr>
							<th scope="col" class="max-w-28 truncate py-1 pr-3 font-normal">{t('On {name}', { name: computer?.name ?? '' })}</th>
							<th scope="col" class="py-1 pr-3 font-normal">{t('Here')}</th>
							<th scope="col" class="py-1 pr-3 font-normal">{t('Status')}</th>
							<th scope="col" class="py-1"><span class="sr-only">{t('Actions')}</span></th>
						</tr>
					</thead>
					{#each rows as r (r.remote)}
						<tbody class="border-t" data-port={r.remote}>
							<tr>
								<th scope="row" class="py-1.5 pr-3 font-mono font-normal">{r.remote}</th>
								<td class="py-1.5 pr-3 font-mono whitespace-nowrap select-text">{r.here}</td>
								<td class="py-1.5 pr-3 whitespace-nowrap" aria-live="polite">{r.status}</td>
								<td class="py-1.5">
									<div class="flex justify-end gap-1.5">
										{#if r.on}
											<Button
												variant="outline"
												size="sm"
												disabled={!r.canOpen}
												aria-label={t('Open port {port}', { port: r.remote })}
												onclick={() => r.state && attempt(() => Browser.OpenURL(portURL(r.state!.local)))}
											>
												{t('Open')}
											</Button>
										{/if}
										<!-- One button for both, so that it keeps the focus. -->
										<Button
											id="port-toggle-{r.remote}"
											variant="outline"
											size="sm"
											disabled={!r.canToggle}
											aria-label={r.on ? t('Turn off port {port}', { port: r.remote }) : t('Turn on port {port}', { port: r.remote })}
											onclick={() => toggle(r.remote, r.on)}
										>
											{r.on ? t('Turn off') : t('Turn on')}
										</Button>
										{#if !r.on}
											<Button variant="outline" size="sm" aria-label={t('Remove port {port}', { port: r.remote })} onclick={() => remove(r.remote)}>{t('Remove')}</Button>
										{/if}
										<Button
											id="port-change-{r.remote}"
											variant="ghost"
											size="icon-sm"
											aria-label={t('Choose the number here for port {port}', { port: r.remote })}
											title={t('Choose the number here')}
											onclick={() => edit(r.remote)}
										>
											<PencilIcon />
										</Button>
									</div>
								</td>
							</tr>
							{#if r.notes.length || r.message}
								<tr>
									<td></td>
									<td colspan="3" class="pb-2 text-xs wrap-anywhere">
										{#each r.notes as note (note)}<p class="text-muted-foreground">{note}</p>{/each}
										{#if r.message}<p class="text-amber-700 dark:text-amber-400" role="status">{tm(r.message)}</p>{/if}
									</td>
								</tr>
							{/if}
						</tbody>
					{/each}
				</table>
			</div>
		{:else if list}
			<p class="text-muted-foreground">{t('No ports yet. Add the number that a dev server on {name} listens on, such as 5173.', { name: computer?.name ?? '' })}</p>
		{/if}
		{#if error}<p class="text-destructive wrap-anywhere" role="alert">{error}</p>{/if}
		{#if form}
			<form onsubmit={save} class="grid gap-3 rounded-lg border p-3" novalidate>
				<div class="flex flex-wrap gap-3">
					{#if form.of === undefined}
						<Field.Field class="min-w-40 flex-1">
							<Field.Label for="port-remote">{t('Port on {name}', { name: computer?.name ?? '' })}</Field.Label>
							<Input id="port-remote" bind:value={form.remote} required inputmode="numeric" maxlength={5} spellcheck="false" autocomplete="off" placeholder="5173" />
						</Field.Field>
					{/if}
					<Field.Field class="min-w-40 flex-1">
						<Field.Label for="port-local">
							{form.of === undefined ? t('Port on this computer (optional)') : t('Port on this computer for port {port}', { port: form.of })}
						</Field.Label>
						<Input id="port-local" bind:value={form.local} inputmode="numeric" maxlength={5} spellcheck="false" autocomplete="off" placeholder={t('The same, or the next free one')} />
					</Field.Field>
				</div>
				{#if formError}<Field.Error class="wrap-anywhere">{formError}</Field.Error>{/if}
				<div class="flex justify-end gap-2">
					<Button variant="outline" size="sm" onclick={cancel}>{t('Cancel')}</Button>
					<Button type="submit" size="sm" disabled={busy}>{form.of === undefined ? t('Add') : t('Save')}</Button>
				</div>
			</form>
		{/if}
		{#if !form}
			<div>
				<Button id="port-add" variant="outline" size="sm" onclick={() => edit()}><PlusIcon /> {t('Add port…')}</Button>
			</div>
		{/if}
		<Dialog.Description class="text-xs">
			{t('Programs on this computer, including agents, can use these addresses while they are on. localhost cookies are shared with them.')}
		</Dialog.Description>
	</Dialog.Content>
</Dialog.Root>
