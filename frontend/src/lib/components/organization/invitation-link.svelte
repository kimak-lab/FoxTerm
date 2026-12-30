<script lang="ts">
	import { Clipboard } from '#lib/infra/desktop.ts';
	import type { Invitation } from '#lib/domain/types.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { errorText } from '#lib/domain/errors.ts';
	import { formatDate, t } from '#lib/domain/i18n/index.ts';

	let { invitation }: { invitation: Invitation } = $props();

	let said = $state('');

	async function copy() {
		try {
			await Clipboard.SetText(invitation.link ?? '');
			said = t('Copied.');
		} catch (e) {
			said = errorText(e);
		}
	}
</script>

<div class="grid gap-2 rounded-lg border px-3 py-2 text-sm" role="status">
	<p class="wrap-anywhere">
		{t('{email} can join until {date} by signing in to this server with this address. Send them the server address, or this link, which has it. Who is signed in there already needs the link. It is not shown again.', { email: invitation.email, date: formatDate(invitation.expires) })}
	</p>
	<div class="flex items-center gap-2">
		<Input readonly value={invitation.link} aria-label={t('Invitation link')} class="font-mono text-xs" onfocus={(e) => e.currentTarget.select()} />
		<Button variant="outline" onclick={copy}>{t('Copy')}</Button>
	</div>
	<p class="text-muted-foreground" aria-live="polite">{said}</p>
</div>
