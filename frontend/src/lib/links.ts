/**
 * Links in terminals to a port of the computer that the terminal is on. What a terminal shows is not
 * trusted, so an address is read the way a browser reads it, not the way it is spelled: 127.1 and
 * LOCALHOST are this computer, and localhost.example.com is not.
 */

export interface LoopbackLink {
	/** The port on the computer of the terminal. */
	port: number;
	/** The whole address, as a browser reads it. */
	address: string;
	secure: boolean;
	/** The name to open the port by on this computer. */
	host: string;
	/** The path, the query, and the fragment. */
	rest: string;
}

/**
 * The host names that a browser connects to on its own computer, once it has read them: localhost,
 * 127.0.0.0/8, and ::1, and also the unspecified addresses that some servers print, and ::1 and 127.0.0.0/8
 * written as IPv6. Names under .localhost are checked separately.
 */
const loopback = /^(localhost|127(\.\d+){3}|0\.0\.0\.0|\[::1?\]|\[::ffff:7f[\da-f]{2}:[\da-f]{1,4}\])$/;

/** The port that a link points to on the computer of its terminal. Undefined for any other link. */
export function loopbackLink(url: string): LoopbackLink | undefined {
	let parsed: URL;
	try {
		parsed = new URL(url);
	} catch {
		return;
	}
	const secure = parsed.protocol === 'https:';
	if (!secure && parsed.protocol !== 'http:') return;
	const name = parsed.hostname.replace(/\.$/, '');
	// A dev server can tell its sites apart by such a name, so it is kept.
	const subdomain = name.endsWith('.localhost');
	if (!subdomain && !loopback.test(name)) return;
	const port = parsed.port ? Number(parsed.port) : secure ? 443 : 80;
	if (!port) return;
	return {
		port,
		address: parsed.href,
		secure,
		host: subdomain ? name : 'localhost',
		rest: parsed.pathname + parsed.search + parsed.hash
	};
}

/** The address of a link when its port has the number local on this computer. */
export const localURL = (link: LoopbackLink, local: number) => `${link.secure ? 'https' : 'http'}://${link.host}:${local}${link.rest}`;
