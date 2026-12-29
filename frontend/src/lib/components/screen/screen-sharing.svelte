<script lang="ts">
	import { untrack } from 'svelte';
	import { RemoteAccessService, Extension, ScreenKind as Kind } from '#lib/infra/backend.ts';
	import type { ScreenStatus as Status } from '#lib/domain/types.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import ScreenMembers from '#lib/components/organization/screen-members.svelte';
	import { Switch } from '#lib/components/ui/switch/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import { errorText } from '#lib/domain/errors.ts';
	import { screenSharing as sharing } from '#lib/state/screen-sharing.svelte.ts';

	interface Props {
		/** The user has stopped sharing, so that nobody can open the screen. */
		stopped: boolean;
		/** Whoever has control can copy and paste between the two computers. */
		clipboard: boolean;
	}

	let { stopped, clipboard }: Props = $props();

	let status = $state.raw<Status>();
	let error = $state('');
	/** Not an error, but what the user should know about their choice. */
	let note = $state('');
	/** What the dialog of the system is open for. */
	let asking = $state<'set-up' | Kind>();

	async function refresh() {
		try {
			status = await RemoteAccessService.ScreenStatus();
		} catch (e) {
			error = errorText(e);
		}
	}

	// Something can be installed, or the extension turned on, while the settings are open.
	$effect(() => {
		untrack(() => void refresh());
		const again = () => void refresh();
		window.addEventListener('focus', again);
		return () => window.removeEventListener('focus', again);
	});

	async function ask(what: 'set-up' | Kind, action: () => Promise<unknown>) {
		if (asking) return;
		asking = what;
		error = note = '';
		try {
			await action();
		} catch (e) {
			error = errorText(e);
		} finally {
			asking = undefined;
		}
		await refresh();
	}

	const setUp = () =>
		ask('set-up', async () => {
			if (!(await RemoteAccessService.SetUpScreen()))
				note = 'Your devices can watch, but not use the mouse and keyboard. To let them, set up again and turn on “Allow Remote Interaction” in the dialog.';
		});

	const share = (kind: Kind) => ask(kind, () => RemoteAccessService.ShareScreen(kind));

	async function allow() {
		error = '';
		try {
			await RemoteAccessService.AllowScreen();
		} catch (e) {
			error = errorText(e);
		}
	}

	async function copyAndPaste(on: boolean) {
		error = '';
		try {
			await RemoteAccessService.SetScreenClipboard(on);
		} catch (e) {
			error = errorText(e);
		}
	}

	const locked: Partial<Record<Extension, string>> = {
		[Extension.ExtensionMissing]:
			'When this computer is locked, GNOME shows its screen to nobody. The GNOME extension “Allow Locked Remote Desktop” changes that. It is not installed, and FoxTerm does not install it.',
		[Extension.ExtensionOff]: 'When this computer is locked, GNOME shows its screen to nobody. The extension “Allow Locked Remote Desktop” is installed, but turned off.',
		[Extension.ExtensionOn]:
			'The extension “Allow Locked Remote Desktop” is on, so a locked screen can be opened too. Whoever unlocks it from a device has to type the password, and it is locked again when nobody watches anymore.'
	};
</script>

<Field.Set>
	<Field.Legend>Screen</Field.Legend>
	{#if error || sharing.error}<p class="text-destructive text-sm wrap-anywhere" role="alert">{error || sharing.error}</p>{/if}
	{#if !status}
		<p class="text-muted-foreground text-sm">Checking this computer…</p>
	{:else if !status.supported}
		<p class="text-muted-foreground text-sm wrap-anywhere">{status.problem}</p>
	{:else}
		<div class="grid gap-4">
			<div class="flex flex-wrap items-center gap-3">
				<div class="min-w-0 flex-1 basis-64 text-sm">
					<p>Let your devices open the screen</p>
					<p class="text-muted-foreground">
						{#if stopped && status.setUp}
							Sharing was stopped, so no device can open the screen.
						{:else if status.setUp}
							Every device above can open this screen at any time, also when nobody is here, and use the mouse and keyboard.
						{:else}
							You choose a screen once in a dialog of your desktop. Then every device above can open it at any time, also when nobody is here, and use the
							mouse and keyboard. Turn on “Allow Remote Interaction” and keep “Allow Clipboard Access” and “Remember this selection” on in that dialog.
						{/if}
					</p>
				</div>
				{#if stopped && status.setUp}<Button size="sm" disabled={!!asking} onclick={allow}>Allow again</Button>{/if}
				<Button variant="outline" size="sm" disabled={!!asking} onclick={setUp}>
					{asking === 'set-up' ? 'Waiting for the dialog…' : status.setUp ? 'Set up again…' : 'Set up…'}
				</Button>
			</div>
			{#if note}<p class="rounded-lg border border-amber-500/70 px-3 py-2 text-sm" role="status">{note}</p>{/if}
			<div class="flex flex-wrap items-center gap-3">
				<div class="min-w-0 flex-1 basis-64 text-sm">
					<label for="screen-clipboard">Copy and paste between the two computers</label>
					<p class="text-muted-foreground" id="screen-clipboard-about">
						Text, pictures, and files, for the device that has control. What is copied on it can be read by the programs here while it has control.
						{#if clipboard && status.setUp && !status.clipboard}
							This does not work yet: set up the screen again, and keep “Allow Clipboard Access” on in the dialog.
						{/if}
					</p>
				</div>
				<Switch id="screen-clipboard" aria-describedby="screen-clipboard-about" bind:checked={() => clipboard, copyAndPaste} />
			</div>
			<div class="flex flex-wrap items-center gap-3">
				<div class="min-w-0 flex-1 basis-64 text-sm">
					<p>Share something else now</p>
					<p class="text-muted-foreground">Until you stop, devices only see what you choose. After that, they cannot open the screen until you allow it again.</p>
				</div>
				<Button variant="outline" size="sm" disabled={!!asking} onclick={() => share(Kind.Window)}>
					{asking === Kind.Window ? 'Waiting for the dialog…' : 'Share a window…'}
				</Button>
				<Button variant="outline" size="sm" disabled={!!asking} onclick={() => share(Kind.Monitor)}>
					{asking === Kind.Monitor ? 'Waiting for the dialog…' : 'Share a screen…'}
				</Button>
			</div>
			<ScreenMembers setUp={status.setUp} />
			{#if sharing.now}
				<div class="flex flex-wrap items-center gap-3 rounded-lg border border-blue-500/50 bg-blue-500/10 px-3 py-2 text-sm" role="status">
					<p class="min-w-0 flex-1 basis-48 wrap-anywhere">{sharing.text}</p>
					{#if sharing.holder}<Button variant="outline" size="sm" onclick={() => sharing.takeBack()}>Take back control</Button>{/if}
					<Button variant="outline" size="sm" onclick={() => sharing.stop()}>Stop</Button>
				</div>
			{/if}
			{#if locked[status.extension]}<p class="text-muted-foreground text-sm">{locked[status.extension]}</p>{/if}
		</div>
	{/if}
</Field.Set>
