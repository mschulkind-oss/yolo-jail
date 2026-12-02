import type { On } from "claude-code";
import { expect, test } from "claude-code/testing";

function baseHandlers(
	on: On,
	opts: {
		settings?: () => Record<string, unknown>;
		model?: string;
		facts?: string;
		exitCode?: number;
		statuses: Array<string | undefined>;
		runs: string[][];
	},
) {
	on("session.start", (_, e) => ({ cwd: e.cwd }));
	on("settings.read", () => ({ value: opts.settings ? opts.settings() : {} }));
	on("session.model", () => ({ value: opts.model ?? "claude-opus-4-6" }));
	on("process.run", (_, e) => {
		opts.runs.push([...e.argv]);
		return {
			value: {
				exitCode: opts.exitCode ?? 0,
				stdout: opts.facts ?? "Bedrock · podman-self\n",
				stderr: "",
				isStdoutTruncated: false,
				isStderrTruncated: false,
			},
		};
	});
	on("ui.status", (_, e) => {
		opts.statuses.push(e.text);
		return { value: undefined };
	});
	on("turn.step", async function* (_, e) {
		return {
			turnId: e.turnId,
			index: e.index,
			answer: "",
			toolUses: [],
			stopReason: "end_turn" as const,
			usage: null,
		};
	});
	on("classic.PostModelSwitch", () => ({}));
}

test("runs the renderer once at interactive session start and pins model + facts", async ($, on) => {
	const statuses: Array<string | undefined> = [];
	const runs: string[][] = [];
	baseHandlers(on, { statuses, runs });

	await $.session.start({ cwd: "/workspace", surface: "terminal", isInteractive: true });

	expect(runs.length).toBe(1);
	expect(runs[0]?.slice(0, 3)).toEqual(["yolo", "internal", "footer"]);
	expect(statuses).toEqual(["claude-opus-4-6 · Bedrock · podman-self"]);
});

test("clears status and stays silent when the renderer fails", async ($, on) => {
	const statuses: Array<string | undefined> = [];
	const runs: string[][] = [];
	baseHandlers(on, { statuses, runs, exitCode: 1, facts: "" });

	await $.session.start({ cwd: "/workspace", surface: "terminal", isInteractive: true });
	for await (const _ of $.turn.step({
		turnId: "t1",
		index: 0,
		model: "claude-sonnet-4-6",
		effort: "high",
		messageCount: 1,
	})) {
		// drain
	}

	expect(runs.length).toBe(1);
	expect(statuses).toEqual([undefined]);
});

test("does nothing and spawns no renderer on a non-interactive (-p / SDK) run", async ($, on) => {
	const statuses: Array<string | undefined> = [];
	const runs: string[][] = [];
	baseHandlers(on, { statuses, runs });

	await $.session.start({ cwd: "/workspace", surface: null, isInteractive: false });

	expect(runs.length).toBe(0);
	expect(statuses).toEqual([]);
});

test("redraws on PostModelSwitch with the new model and no effort", async ($, on) => {
	const statuses: Array<string | undefined> = [];
	const runs: string[][] = [];
	baseHandlers(on, { statuses, runs });

	await $.session.start({ cwd: "/workspace", surface: "terminal", isInteractive: true });
	for await (const _ of $.turn.step({
		turnId: "t1",
		index: 0,
		model: "claude-opus-4-6",
		effort: "high",
		messageCount: 1,
	})) {
		// drain
	}
	await $.classic.PostModelSwitch({
		from_model: "claude-opus-4-6",
		to_model: "claude-sonnet-4-6",
		requested_model: "sonnet",
		source: "command",
		context_tokens: 1000,
		prompt_cache_warm: false,
		cache_ttl: "5m",
		estimated_cache_write_usd: 0,
		pricing: "default",
	});

	expect(runs.length).toBe(1);
	expect(statuses).toEqual([
		"claude-opus-4-6 · Bedrock · podman-self",
		"claude-opus-4-6 · high · Bedrock · podman-self",
		"claude-sonnet-4-6 · Bedrock · podman-self",
	]);
});

test("yields to yolo's own statusLine command, but stays beside a user's own statusLine", async ($, on) => {
	const statuses: Array<string | undefined> = [];
	const runs: string[][] = [];
	let currentSettings: Record<string, unknown> = {
		statusLine: {
			type: "command",
			command: "yolo internal footer --agent claude",
		},
	};
	baseHandlers(on, {
		statuses,
		runs,
		settings: () => currentSettings,
	});

	await $.session.start({ cwd: "/workspace", surface: "terminal", isInteractive: true });
	expect(runs.length).toBe(0);
	expect(statuses).toEqual([undefined]);

	// Now with a user's own statusLine: plugin stays active beside it (CM-D2).
	currentSettings = {
		statusLine: {
			type: "command",
			command: "/usr/local/bin/my-statusline",
		},
	};
	await $.session.start({ cwd: "/workspace", surface: "terminal", isInteractive: true });
	expect(runs.length).toBe(1);
	expect(statuses).toEqual([undefined, "claude-opus-4-6 · Bedrock · podman-self"]);
});

test("redraws on main-loop turn.step and ignores subagent turn.step", async ($, on) => {
	const statuses: Array<string | undefined> = [];
	const runs: string[][] = [];
	baseHandlers(on, { statuses, runs });

	await $.session.start({ cwd: "/workspace", surface: "terminal", isInteractive: true });
	for await (const _ of $.turn.step({
		turnId: "t1",
		index: 0,
		model: "claude-haiku-4-5",
		effort: "low",
		messageCount: 1,
		agentId: "subagent-1",
	})) {
		// subagent step must be ignored
	}
	for await (const _ of $.turn.step({
		turnId: "t1",
		index: 1,
		model: "claude-opus-4-6",
		effort: "medium",
		messageCount: 2,
	})) {
		// main-loop step updates effort
	}

	expect(runs.length).toBe(1);
	expect(statuses).toEqual([
		"claude-opus-4-6 · Bedrock · podman-self",
		"claude-opus-4-6 · medium · Bedrock · podman-self",
	]);
});
