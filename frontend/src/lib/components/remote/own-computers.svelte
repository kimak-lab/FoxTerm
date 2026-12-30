<script lang="ts">
	import LaptopIcon from '@lucide/svelte/icons/laptop';
	import { onDestroy } from 'svelte';
	import { on } from '#lib/infra/events.ts';
	import { RemoteComputersService } from '#lib/infra/backend.ts';
	import type { OwnComputer } from '#lib/domain/types.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import { errorText } from '#lib/domain/errors.ts';
	import { t, tm } from '#lib/domain/i18n/index.ts';

	interface Props {
		/** Whether the user is adding one by its address. */
		disabled: boolean;
		onadded: (id: string) => void;
	}

	let { disabled, onadded }: Props = $props();

	let list = $state.raw<OwnComputer[]>();
	let error = $state('');
	let adding = $state('');
	let call: ReturnType<typeof RemoteComputersService.AddOwn> | undefined;

	const several = $derived(new Set(list?.map((c) => `${c.account} ${c.org}`)).size > 1);

	async function load() {
		try {
			list = (await RemoteComputersService.OwnComputers()) ?? [];
		} catch (e) {
			list ??= [];
			error = errorText(e);
		}
	}

	$effect(() => {
		void load();
		return on('organizations', () => void load());
	});
	onDestroy(() => void call?.cancel());

	async function add(c: OwnComputer) {
		error = '';
		adding = c.device;
		try {
			call = RemoteComputersService.AddOwn(c.account, c.org, c.device);
			const result = await call;
			if (result.id) onadded(result.id);
			else error = result.message;
		} catch (e) {
			error = errorText(e);
		} finally {
			call = undefined;
			adding = '';
		}
	}
</script>

<section class="grid gap-2" aria-labelledby="own-computers">
	<h3 id="own-computers" class="text-sm font-medium">{t('Your computers')}</h3>
	{#if list?.length}
		<ul class="grid max-h-60 gap-2 overflow-y-auto">
			{#each list as c (`${c.account} ${c.org} ${c.device}`)}
				<li class="flex items-center gap-3 rounded-lg border px-3 py-2 text-sm">
					<LaptopIcon class="text-muted-foreground size-4 shrink-0" />
					<div class="min-w-0 flex-1">
						<p class="truncate font-medium">{c.name || t('A computer')}</p>
						{#if several}<p class="text-muted-foreground truncate text-xs">{c.organization}</p>{/if}
					</div>
					<Button size="sm" disabled={disabled || !!adding} aria-label={t('Add {name}', { name: c.name })} onclick={() => add(c)}>
						{adding === c.device ? t('Adding…') : t('Add')}
					</Button>
				</li>
			{/each}
		</ul>
	{:else if list}
		<p class="text-muted-foreground text-sm">
			{t('Nothing to add. A computer shows up here once FoxTerm is open there, signed in to the same organization with your account, and Settings > Remote access is on.')}
		</p>
	{:else}
		<p class="text-muted-foreground text-sm" role="status">{t('Loading…')}</p>
	{/if}
	{#if error}<p class="text-destructive text-sm wrap-anywhere" role="alert">{tm(error)}</p>{/if}
</section>
