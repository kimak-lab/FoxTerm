<script lang="ts">
	import WarningIcon from '@lucide/svelte/icons/triangle-alert';
	import { BrowserService } from '#lib/infra/backend.ts';
	import type { ProfileAccess, Access, Profile } from '#lib/domain/types.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Checkbox } from '#lib/components/ui/checkbox/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import * as RadioGroup from '#lib/components/ui/radio-group/index.js';
	import { errorText } from '#lib/domain/errors.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	interface Props {
		profile: Profile;
		access: ProfileAccess;
		/** The tools that agents use the browser with are not downloaded yet. */
		missing: boolean;
		/** Reads again who may use the profile. */
		refresh: () => Promise<ProfileAccess | undefined>;
		onclose: () => void;
	}

	let { profile, access, missing, refresh, onclose }: Props = $props();

	const uid = $props.id();

	// Later changes are not shown, because the user allows a project in the folder that they saw. The app
	// refuses to save if that is another one by now.
	// svelte-ignore state_referenced_locally
	let projects = $state.raw(access.projects ?? []);
	// svelte-ignore state_referenced_locally
	let mode = $state(access.all ? 'all' : 'chosen');
	// svelte-ignore state_referenced_locally
	let chosen = $state.raw(access.all ? [] : projects.filter((p) => p.allowed).map((p) => p.id));
	/** Projects that got another folder while the dialog was open. */
	let moved = $state.raw<string[]>([]);
	let error = $state('');
	let busy = $state(false);
	let cancel = $state<HTMLElement | null>(null);

	/** The user has chosen something before, which can be taken back. */
	const had = $derived(access.all || (access.projects ?? []).some((p) => p.allowed || p.changed));
	const complete = $derived(mode === 'all' || chosen.length > 0);

	const choose = (id: string, on: boolean) => (chosen = on ? [...chosen, id] : chosen.filter((c) => c !== id));

	async function save(next: Access) {
		if (busy) return;
		busy = true;
		error = '';
		try {
			await BrowserService.SetAgentAccess(profile.id, next);
			onclose();
		} catch (e) {
			error = errorText(e);
			await lookAgain();
			// The button that was used may be disabled now, which would leave the focus nowhere.
			cancel?.focus();
		} finally {
			busy = false;
		}
	}

	const allow = () =>
		save(
			mode === 'all'
				? { all: true }
				: { projects: projects.filter((p) => chosen.includes(p.id)).map(({ id, path }) => ({ id, path })) }
		);

	/** Shows the projects as they are now. What is somewhere else has to be chosen again. */
	async function lookAgain() {
		const now = (await refresh())?.projects;
		if (!now) return;
		const before = new Map(projects.map((p) => [p.id, p.path]));
		projects = now;
		const elsewhere = now.filter((p) => chosen.includes(p.id) && before.get(p.id) !== p.path).map((p) => p.id);
		moved = [...moved, ...elsewhere];
		chosen = chosen.filter((id) => !elsewhere.includes(id) && now.some((p) => p.id === id));
	}
</script>

<Dialog.Root open onOpenChange={(open) => !open && onclose()}>
	<!-- Cancel gets the focus, so that Enter never allows anything by itself. -->
	<Dialog.Content
		class="max-h-[calc(100svh-1rem)] grid-rows-[auto_minmax(0,1fr)_auto] sm:max-w-lg"
		onOpenAutoFocus={(e) => {
			e.preventDefault();
			cancel?.focus();
		}}
	>
		<Dialog.Header>
			<Dialog.Title class="pr-8 wrap-anywhere">{t('Let agents use the profile {name}?', { name: profile.name })}</Dialog.Title>
		</Dialog.Header>
		<div class="flex min-h-0 flex-col gap-3">
			<!-- The room around it is for the focus ring. It can be scrolled with the keyboard. -->
			<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
			<div class="focus-visible:ring-ring/50 -m-1 grid min-h-0 content-start gap-4 overflow-y-auto rounded-lg p-1 outline-none focus-visible:ring-3" tabindex="0" role="region" aria-label={t('What agents can do, and in which projects')}>
				<Dialog.Description class="grid gap-2 wrap-anywhere">
					<p>
						{t('Agents in the projects you allow can then open web pages with this profile, click, type, and upload files of their project, without asking you each time.')}
						{const rest = $derived(t('{everything}, on every website where you sign in with it.').split('{everything}'))}
						{rest[0]}<strong class="text-foreground font-medium">{t('They can read and use everything that this profile is logged in to')}</strong>{rest[1]}
					</p>
					<ul class="ml-4 grid list-disc gap-1">
						<li>{t('They can open every website, except the ones you ban in Settings > Browser.')}</li>
						<li>{t('What they read, also in screenshots, becomes part of their conversation, which goes to the AI provider.')}</li>
						<li>{t('You are not asked in sessions that ask before other actions either.')}</li>
						<li>{t('In the permission mode “Plan only” of Claude Code, only the tools that read work.')}</li>
						<li>
							{t('In the permission mode “Auto, checked by a classifier”, the classifier does not check what they do in the browser. It does not stop an agent that a web page has misled.')}
						</li>
						<li>{t('Sessions that agents on other computers open never get the browser.')}</li>
						<li>
							{t('A session gets the browser when it opens. For one that is already running, end it, for example with /exit, then open it again: its conversation continues.')}
						</li>
						<li>
							{t('A session gets one profile. If several allow its project, it is the oldest that names the project, or else the oldest one for all projects.')}
						</li>
					</ul>
				</Dialog.Description>
				<p class="flex gap-2 rounded-lg bg-amber-500/10 px-3 py-2">
					<WarningIcon class="mt-0.5 size-4 shrink-0 text-amber-600 dark:text-amber-400" />
					{t('A web page can try to make an agent misuse your logins. In this profile, sign in only to what you are ready to let an agent use.')}
				</p>
				{#if missing}
					<p class="rounded-lg border px-3 py-2">
						{t('Agents also need the browser tools. After this, download them under Browser tools for agents, below the profiles.')}
					</p>
				{/if}
				<Field.Set class="min-w-0 gap-3">
					<Field.Legend variant="label" id="{uid}-legend">{t('Projects')}</Field.Legend>
					<RadioGroup.Root bind:value={mode} aria-labelledby="{uid}-legend" class="gap-3">
						<div class="grid gap-2">
							<Field.Field orientation="horizontal">
								<RadioGroup.Item id="{uid}-chosen" value="chosen" />
								<Field.Label for="{uid}-chosen" class="font-normal">{t('Chosen projects')}</Field.Label>
							</Field.Field>
							{#if mode === 'chosen'}
								<ul class="ml-6 divide-y rounded-lg border" aria-label={t('Projects')}>
									{#each projects as p (p.id)}
										{const on = $derived(chosen.includes(p.id))}
										<li class="flex items-start gap-2 px-3 py-2">
											<Checkbox id="{uid}-{p.id}" class="mt-0.5" bind:checked={() => on, (value) => choose(p.id, value)} />
											<Field.Label for="{uid}-{p.id}" class="w-full min-w-0 flex-1 flex-col items-start gap-0.5 font-normal">
												<span class="wrap-anywhere">{p.name}</span>
												<span class="text-muted-foreground text-xs wrap-anywhere">{p.path}</span>
												{#if !on && (p.changed || moved.includes(p.id))}
													<span class="text-xs text-amber-600 dark:text-amber-400">{t('Folder changed. Allow again')}</span>
												{/if}
											</Field.Label>
										</li>
									{:else}
										<li class="text-muted-foreground px-3 py-2">{t('There are no projects on this computer yet.')}</li>
									{/each}
								</ul>
							{/if}
						</div>
						<Field.Field orientation="horizontal">
							<RadioGroup.Item id="{uid}-all" value="all" />
							<Field.Content>
								<Field.Label for="{uid}-all" class="font-normal">{t('All projects on this computer')}</Field.Label>
								<Field.Description>{t('Also ones that are added later, by you or by an agent.')}</Field.Description>
							</Field.Content>
						</Field.Field>
					</RadioGroup.Root>
					{#if had}
						<Field.Description>{t('Taking a project away cuts off its agents and closes the browser that agents use with this profile.')}</Field.Description>
					{/if}
				</Field.Set>
			</div>
			{#if error}<Field.Error class="max-h-20 shrink-0 overflow-y-auto wrap-anywhere">{error}</Field.Error>{/if}
		</div>
		<Dialog.Footer>
			{#if had}
				<Button variant="destructive" class="sm:mr-auto" disabled={busy} onclick={() => save({})}>{t('Remove access')}</Button>
			{/if}
			<Button bind:ref={cancel} variant="outline" onclick={onclose}>{t('Cancel')}</Button>
			<Button disabled={busy || !complete} onclick={allow}>{had ? t('Save') : t('Allow')}</Button>
		</Dialog.Footer>
	</Dialog.Content>
</Dialog.Root>
