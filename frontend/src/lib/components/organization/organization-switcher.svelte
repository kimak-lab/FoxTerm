<script lang="ts">
	import ChevronIcon from '@lucide/svelte/icons/chevrons-up-down';
	import OrganizationIcon from '@lucide/svelte/icons/building-2';
	import * as DropdownMenu from '#lib/components/ui/dropdown-menu/index.js';
	import * as Sidebar from '#lib/components/ui/sidebar/index.js';
	import { keyOf, labelOf, waitingBy } from '#lib/domain/focus.ts';
	import { needsYou } from '#lib/state/labels.ts';
	import { organizations } from '#lib/state/organizations.svelte.ts';
	import { projects } from '#lib/state/projects.svelte.ts';
	import { shell } from '#lib/state/shell.svelte.ts';
	import { t, tn } from '#lib/domain/i18n/index.ts';

	const list = $derived(organizations.memberships.map((m) => ({ key: keyOf(m), label: labelOf(m, organizations.memberships) })));
	const chosen = $derived(keyOf(organizations.focus));
	const label = $derived(list.find((o) => o.key === chosen)?.label ?? '');
	const waiting = $derived(waitingBy(projects.local, (id) => organizations.homeOf(id), (p) => p.terminals?.filter(needsYou).length ?? 0));
	/** What needs the user in projects that are not in the list now. */
	const elsewhere = $derived([...waiting].reduce((sum, [key, count]) => (key === chosen ? sum : sum + count), 0));
	const elsewhereLabel = $derived(tn(elsewhere, '{count} terminal needs you in other organizations', '{count} terminals need you in other organizations'));
</script>

{#if list.length > 1}
	<div class="border-b p-2">
		<DropdownMenu.Root>
			<DropdownMenu.Trigger>
				{#snippet child({ props })}
					<Sidebar.MenuButton {...props} title={elsewhere ? elsewhereLabel : label} aria-label="{t('Organization: {name}', { name: label })}{elsewhere ? `. ${elsewhereLabel}` : ''}">
						<OrganizationIcon />
						<span class="min-w-0 flex-1 truncate">{label}</span>
						{#if elsewhere}<span class="shrink-0 text-xs text-amber-600 dark:text-amber-400">{t('{count} elsewhere', { count: elsewhere })}</span>{/if}
						<ChevronIcon class="text-muted-foreground" />
					</Sidebar.MenuButton>
				{/snippet}
			</DropdownMenu.Trigger>
			<DropdownMenu.Content align="start" class="max-w-80 min-w-(--bits-dropdown-menu-anchor-width)">
				<DropdownMenu.RadioGroup value={chosen} onValueChange={(key) => projects.focusOn(key)}>
						{#each list as o (o.key)}
						{const count = $derived(waiting.get(o.key))}
						<DropdownMenu.RadioItem value={o.key} closeOnSelect>
							<span class="min-w-0 flex-1 truncate" title={o.label}>{o.label}</span>
							{#if count}<span class="shrink-0 text-xs text-amber-600 dark:text-amber-400">{t('{count} waiting', { count })}</span>{/if}
						</DropdownMenu.RadioItem>
					{/each}
				</DropdownMenu.RadioGroup>
				{#if projects.local.length}
					<DropdownMenu.Separator />
					<DropdownMenu.Item onSelect={() => (shell.movingProjects = {})}>{t('Move projects…')}</DropdownMenu.Item>
				{/if}
			</DropdownMenu.Content>
		</DropdownMenu.Root>
	</div>
{/if}
