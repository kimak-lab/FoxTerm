<script lang="ts">
	import CalendarIcon from '@lucide/svelte/icons/calendar';
	import { CalendarDate } from '@internationalized/date';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Calendar } from '#lib/components/ui/calendar/index.js';
	import * as Popover from '#lib/components/ui/popover/index.js';
	import { dayTime } from '#lib/domain/board.ts';
	import { cn } from '#lib/utils.js';
	import { formatDate, locale, t } from '#lib/domain/i18n/index.ts';

	/** A day such as 2027-01-31, or "". */
	let { id, value, disabled = false, late = false, onselect }: { id?: string; value: string; disabled?: boolean; late?: boolean; onselect: (value: string) => void } = $props();

	let open = $state(false);

	const date = $derived.by(() => {
		const [year, month, day] = value.split('-').map(Number);
		return day ? new CalendarDate(year, month, day) : undefined;
	});

	function select(next: string) {
		open = false;
		if (next !== value) onselect(next);
	}
</script>

<Popover.Root bind:open>
	<Popover.Trigger>
		{#snippet child({ props })}
			<Button {...props} {id} variant="outline" size="sm" {disabled} class={cn('h-8 w-full justify-start font-normal', !value && 'text-muted-foreground', late && 'text-destructive')}>
				<CalendarIcon />{value ? formatDate(dayTime(value)) : t('None')}
			</Button>
		{/snippet}
	</Popover.Trigger>
	<Popover.Content class="w-auto p-0" align="start">
		<Calendar type="single" value={date} placeholder={date} locale={locale() === 'id' ? 'id-ID' : 'en-US'} onValueChange={(d) => select(d ? d.toString() : '')} initialFocus />
		{#if value}<Button variant="ghost" size="sm" class="mx-2 mb-2" onclick={() => select('')}>{t('Remove date')}</Button>{/if}
	</Popover.Content>
</Popover.Root>
