/** Names that the action concerns. names has the first ones, and count how many there are. */
export interface Detail {
	label: string;
	names: string[];
	count: number;
}

export interface Question {
	title: string;
	description: string;
	action: string;
	run: (checked: boolean) => Promise<unknown>;
	/** What is shown below the description, such as files that will be deleted. */
	details?: Detail[];
	/** A choice that goes with the action. It is off at first. */
	option?: string;
	/** The label of the button that does nothing. */
	cancel?: string;
	/** The action cannot be taken. The description says why. */
	blocked?: boolean;
	/** Why an earlier attempt did nothing. */
	problem?: string;
}
