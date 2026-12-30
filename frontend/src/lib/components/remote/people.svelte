<script lang="ts">
	import PersonBadge from '#lib/components/common/person-badge.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import * as Popover from '#lib/components/ui/popover/index.js';
	import { follow } from '#lib/state/follow.svelte.ts';
	import { Switch } from '#lib/components/ui/switch/index.js';
	import { nameOf, others, whereabouts } from '#lib/domain/people.ts';
	import { presence } from '#lib/state/presence.svelte.ts';
	import { projects } from '#lib/state/projects.svelte.ts';
	import { t, tn } from '#lib/domain/i18n/index.ts';

	/** How many badges the header has room for. The rest is counted. */
	const SHOWN = 3;

	/** Of the computer that has the project on display, "" for this one. */
	let { computer = '', ref = $bindable(null) }: { computer?: string; ref?: HTMLButtonElement | null } = $props();

	let open = $state(false);

	const list = $derived(presence.on(computer));
	const rest = $derived(others(list));
	/** The user first. */
	const everyone = $derived([...list.filter((p) => p.you), ...rest]);
	const label = $derived(
		tn(rest.length, '{count} other is connected: {names}', '{count} others are connected: {names}', { names: rest.map(nameOf).join(', ') })
	);
</script>

<!-- Without anyone else, there is nothing to show. -->
{#if rest.length}
	<Popover.Root bind:open>
		<Popover.Trigger>
			{#snippet child({ props })}
				<Button {...props} bind:ref variant="ghost" size="sm" class="shrink-0 gap-1 px-1" aria-label={label} title={label}>
					<span class="flex -space-x-1">
						{#each rest.slice(0, SHOWN) as person (person.id)}<PersonBadge {person} />{/each}
					</span>
					{#if rest.length > SHOWN}<span class="text-muted-foreground text-xs">+{rest.length - SHOWN}</span>{/if}
				</Button>
			{/snippet}
		</Popover.Trigger>
		<!-- Following gives the keyboard to its Stop button, not back to the button of this list. -->
		<Popover.Content align="end" class="w-72 gap-3" onCloseAutoFocus={(e) => follow.active && e.preventDefault()}>
			<h3 class="text-sm font-medium">{t('Connected')}</h3>
			<!-- It can be scrolled with the keyboard. -->
			<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
			<ul class="flex max-h-64 flex-col gap-2 overflow-y-auto" tabindex="0" aria-label={t('Connected people')}>
				{#each everyone as person (person.id)}
					<li class="flex min-w-0 items-center gap-2">
						<PersonBadge {person} typing={!!person.typing && !person.you} />
						<div class="min-w-0 flex-1 text-xs">
							<p class="flex gap-1">
								<span class="truncate font-medium" title={nameOf(person)}>{nameOf(person)}</span>
								{#if person.you}<span class="text-muted-foreground shrink-0">{t('(you)')}</span>{/if}
							</p>
							{const where = $derived(
								person.you
									? presence.hidden
										? t('Your location is hidden')
										: whereabouts(person, projects.list)
									: whereabouts(person, projects.list)
							)}
							<p class="text-muted-foreground truncate" title={where}>{where}</p>
							{#if person.follows}<p class="text-muted-foreground">{t('Follows you')}</p>{/if}
						</div>
						{#if person.canFollow}
							<Button
								variant="outline"
								size="xs"
								aria-label={t('Follow {name}', { name: nameOf(person) })}
								onclick={() => {
									if (follow.start(computer, person)) open = false;
								}}
							>
								{t('Follow')}
							</Button>
						{/if}
					</li>
				{/each}
			</ul>
			<Field.Field orientation="horizontal" class="border-t pt-3">
				<Field.Content>
					<Field.Label for="hide-where">{t('Hide where I am')}</Field.Label>
					<Field.Description class="text-xs">{t('Others still see that you are connected.')}</Field.Description>
				</Field.Content>
				<Switch id="hide-where" bind:checked={() => presence.hidden, (hidden) => presence.setHidden(hidden)} />
			</Field.Field>
		</Popover.Content>
	</Popover.Root>
{/if}
