<script lang="ts">
	import { tick } from 'svelte';
	import { BrowserService } from '#lib/infra/backend.ts';
	import type { BannedSites } from '#lib/domain/types.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { errorText } from '#lib/domain/errors.ts';
	import Confirm from '#lib/components/common/confirm.svelte';
	import type { Question } from '#lib/domain/question.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	const uid = $props.id();

	/** The sites that agents may not open. Not set until they have been read. */
	let banned = $state.raw<BannedSites>();
	let site = $state('');
	let error = $state('');
	/** What the last change did, which screen readers announce. */
	let done = $state('');
	let busy = $state(false);
	let question = $state.raw<Question>();
	let input = $state<HTMLElement | null>(null);
	let list = $state<HTMLUListElement>();

	async function load() {
		try {
			banned = await BrowserService.BannedSites();
		} catch (e) {
			banned = undefined;
			error = errorText(e);
		}
	}

	$effect(() => {
		void load();
	});

	async function add(e: SubmitEvent) {
		e.preventDefault();
		if (busy || !site.trim()) return;
		busy = true;
		error = done = '';
		try {
			const added = await BrowserService.BanSite(site);
			site = '';
			done = t('Agents can no longer open {site}.', { site: added });
		} catch (e) {
			error = errorText(e);
		} finally {
			await load();
			busy = false;
		}
	}

	async function remove(name: string, at: number) {
		if (busy) return;
		busy = true;
		error = done = '';
		try {
			await BrowserService.UnbanSite(name);
			done = t('Agents can open {site} again.', { site: name });
		} catch (e) {
			error = errorText(e);
		} finally {
			await load();
			busy = false;
		}
		// The button is gone, so the focus moves to the one that took its place.
		await tick();
		const buttons = list?.querySelectorAll<HTMLElement>('button');
		(buttons?.[Math.min(at, buttons.length - 1)] ?? input)?.focus();
	}

	function askReset() {
		error = done = '';
		question = {
			title: t('Start a new list of banned sites?'),
			description: t(
				'The sites that you banned before cannot be read any more. With a new list, agents get the browser again and can open every website that you do not add to it.'
			),
			action: t('Start a new list'),
			run: async () => {
				try {
					await BrowserService.ResetBannedSites();
				} finally {
					await load();
				}
				// Not before the dialog has closed, which would take the focus away again.
				setTimeout(() => input?.focus(), 50);
			}
		};
	}
</script>

{#if banned || error}
	<Field.Set class="min-w-0">
		<Field.Legend>{t('Sites that agents may not open')}</Field.Legend>
		<Field.Description>
			{t('Agents can open every website except these, with every profile for agents. A site counts with its subdomains, on every port. localhost, or 127.0.0.1, means this computer. Only the name or address as you enter it is covered, not another one that leads to the same server.')}
		</Field.Description>
		<div class="grid gap-3">
			{#if banned?.lost}
				<div class="bg-destructive/10 grid justify-items-start gap-2 rounded-lg px-3 py-2">
					<p class="text-destructive text-sm" role="alert">
						{t('The list of banned sites is damaged, or was changed outside FoxTerm. No agent gets a browser until you start a new list.')}
					</p>
					<Button variant="outline" size="sm" onclick={askReset}>{t('Start a new list…')}</Button>
				</div>
			{/if}
			{#if banned}
				<form onsubmit={add} class="flex flex-wrap items-end gap-2">
					<Field.Field class="min-w-0 flex-1 basis-48">
						<Field.Label for="{uid}-site">{t('Site')}</Field.Label>
						<Input
							bind:ref={input}
							id="{uid}-site"
							bind:value={site}
							placeholder="example.com"
							spellcheck="false"
							autocapitalize="off"
							autocomplete="off"
							aria-invalid={!!error}
							aria-describedby={error ? `${uid}-error` : undefined}
						/>
					</Field.Field>
					<!-- Not disabled while saving, which would take the focus away. -->
					<Button type="submit" variant="outline" disabled={!site.trim()}>{t('Add site')}</Button>
				</form>
			{/if}
			{#if error}<Field.Error id="{uid}-error" class="wrap-anywhere">{error}</Field.Error>{/if}
			<p class="sr-only" role="status">{done}</p>
			{#if banned?.sites?.length}
				<ul bind:this={list} class="divide-y rounded-lg border" aria-label={t('Sites that agents may not open')}>
					{#each banned.sites as name, i (name)}
						<li class="flex items-center gap-3 px-3 py-1.5">
							<span class="min-w-0 flex-1 text-sm wrap-anywhere">{name}</span>
							<Button variant="ghost" size="sm" aria-label={t('Remove {site} from the banned sites', { site: name })} onclick={() => remove(name, i)}>{t('Remove')}</Button>
						</li>
					{/each}
				</ul>
			{:else if banned && !banned.lost}
				<p class="text-muted-foreground text-sm">{t('No site is banned.')}</p>
			{/if}
			<Field.Description>
				{t('A change closes the browsers that agents are using, and holds from their next action. Windows that you open yourself are not restricted, except ones that open in a browser that agents started. While the list has a site, that browser connects to websites directly, not through the proxy of this computer, and without WebRTC over UDP, which calls and some games use. Also, each time it starts, the service workers and the HTTP cache of the profile are deleted; its logins stay.')}
			</Field.Description>
		</div>
	</Field.Set>
{/if}

{#if question}<Confirm {question} onclose={() => (question = undefined)} />{/if}
