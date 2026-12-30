<script lang="ts">
	import { Browser } from '#lib/infra/desktop.ts';
	import { onMount } from 'svelte';
	import { RemoteComputersService, Connection } from '#lib/infra/backend.ts';
	import * as AlertDialog from '#lib/components/ui/alert-dialog/index.js';
	import { localURL, type LoopbackLink } from '#lib/domain/links.ts';
	import { portRow, turnedOn } from '#lib/domain/ports.ts';
	import { errorText } from '#lib/domain/errors.ts';
	import { projects } from '#lib/state/projects.svelte.ts';
	import { t, tm } from '#lib/domain/i18n/index.ts';

	/**
	 * A click on a link in a terminal of another computer that points to a port of that computer. A port
	 * that is open here is opened at once. Otherwise the user is asked first, because any program in a
	 * terminal can print a link to any port.
	 */
	let { terminalId, link, onclose }: { terminalId: string; link: LoopbackLink; onclose: () => void } = $props();

	// The terminal and the link stay the same while this component exists. They are read once, because
	// turnOnAndOpen goes on after the component is gone, when the props are no longer there.
	// svelte-ignore state_referenced_locally
	const target = link;
	// svelte-ignore state_referenced_locally
	const projectId = projects.list.find((p) => p.terminals?.some((one) => one.id === terminalId))?.id ?? '';
	const computer = $derived(projects.computerOf(projectId));
	const online = $derived(computer?.status === Connection.Online);
	const port = $derived(projects.portStates(projectId).find((p) => p.remote === target.port));

	let ask = $state(false);
	let opening = $state(false);
	let error = $state('');
	let cancelled = false;

	onMount(() => {
		if (port && portRow({ remote: target.port }, port, online).canOpen) {
			void Browser.OpenURL(localURL(target, port.local));
			onclose();
		} else if (computer) ask = true;
		else onclose();
	});

	/** The port as it is now, which can be newer than the last event. */
	async function current() {
		const computers = (await RemoteComputersService.List()) ?? [];
		return computers.flatMap((c) => c.ports ?? []).find((p) => p.projectId === projectId && p.remote === target.port);
	}

	async function turnOnAndOpen() {
		opening = true;
		error = '';
		const wasOn = turnedOn(port);
		try {
			const list = (await RemoteComputersService.Ports(projectId)) ?? [];
			if (!list.some((p) => p.remote === target.port)) await RemoteComputersService.AddPort(projectId, { remote: target.port, local: 0 });
			if (cancelled) return;
			await RemoteComputersService.TurnOnPort(projectId, target.port);
			// TurnOnPort returns before the port is open.
			for (;;) {
				const state = cancelled ? undefined : await current();
				if (cancelled) {
					if (!wasOn) await RemoteComputersService.TurnOffPort(projectId, target.port);
					return;
				}
				if (state?.status === 'on') {
					if (state.blocked) {
						error = t('Your browser blocks port {local}. Choose another number for this computer in Ports.', { local: state.local });
						return;
					}
					await Browser.OpenURL(localURL(target, state.local));
					onclose();
					return;
				}
				if (!turnedOn(state)) throw new Error(state?.message || t('The port was turned off.'));
				await new Promise((resolve) => setTimeout(resolve, 200));
			}
		} catch (e) {
			error = errorText(e);
		} finally {
			opening = false;
		}
	}

	function cancel() {
		cancelled = true;
		onclose();
	}
</script>

{#if ask && computer}
	<AlertDialog.Root open onOpenChange={(open) => !open && cancel()}>
		<AlertDialog.Content class="max-h-[calc(100svh-2rem)] overflow-y-auto">
			<AlertDialog.Header>
				<AlertDialog.Title class="wrap-anywhere">{t('Open port {port} of {name}?', { port: target.port, name: computer.name })}</AlertDialog.Title>
				<AlertDialog.Description class="wrap-anywhere">
					{t('The link points to localhost on {name}, not on this computer. FoxTerm can make port {port} of {name} available here.', { port: target.port, name: computer.name })}
				</AlertDialog.Description>
			</AlertDialog.Header>
			<p class="bg-muted max-h-24 min-w-0 overflow-y-auto rounded-md px-2 py-1 font-mono text-xs wrap-anywhere select-text" data-address>
				{target.address}
			</p>
			<p class="text-muted-foreground text-xs">
				{t('Programs on this computer, including agents, can use the port while it is on. localhost cookies are shared with them.')}
			</p>
			{#if !online}
				<p class="text-xs" role="status">{t('{name} is not connected. The port cannot be opened until it is.', { name: computer.name })}</p>
			{:else if opening}
				<p class="text-xs wrap-anywhere" role="status">{port?.message ? tm(port.message) : t('Connecting…')}</p>
			{/if}
			{#if error}<p class="text-destructive text-sm wrap-anywhere" role="alert">{error}</p>{/if}
			<AlertDialog.Footer>
				<AlertDialog.Cancel>{t('Cancel')}</AlertDialog.Cancel>
				<AlertDialog.Action disabled={opening || !online} onclick={turnOnAndOpen}>{t('Turn on and open')}</AlertDialog.Action>
			</AlertDialog.Footer>
		</AlertDialog.Content>
	</AlertDialog.Root>
{/if}
