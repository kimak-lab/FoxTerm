/** Starts to count, and returns how many milliseconds of work were done since. Unlike the time, that is about the same while the computer is busy. */
export function work() {
	const start = process.cpuUsage();
	return () => {
		const { user, system } = process.cpuUsage(start);
		return (user + system) / 1000;
	};
}
