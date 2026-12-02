// yolo's segment in Claude Code's footer (docs/research/claude-code-extensions-footer.md):
// one status entry under the prompt, pinned once per interactive session from
// `yolo internal footer`, and redrawn in-process as the model or effort level changes.
//
// FOOTER_ARGS is written as strict JSON on purpose. internal/footer's adapter tests read the
// array out of this file and run it against the real renderer, and TestBridgedRoutesAreMarked
// checks the --bridged list against the shipped providers, so the flags cannot drift from what
// the renderer reads without a test failing.
//
// Yield rule (CM-D2): if the merged settings carry a statusLine naming `yolo internal footer`,
// this plugin clears its entry and draws nothing so yolo's facts never show twice. A user's
// own statusLine command is left alone and yolo's status entry stays beside it.
import type { EngineInterface, Register } from "claude-code";

const FOOTER_ARGS = [
	"internal", "footer",
	"--agent", "claude",
	"--login", "Claude subscription",
	"--truthy", "1,true,yes,on",
	"--switch", "CLAUDE_CODE_USE_BEDROCK=bedrock",
	"--switch", "CLAUDE_CODE_USE_FOUNDRY=foundry",
	"--switch", "CLAUDE_CODE_USE_ANTHROPIC_AWS=anthropic-aws",
	"--switch", "CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD=anthropic-google-cloud",
	"--switch", "CLAUDE_CODE_USE_MANTLE=mantle",
	"--switch", "CLAUDE_CODE_USE_VERTEX=vertex",
	"--words", "bedrock=Bedrock",
	"--words", "openai-codex=ChatGPT subscription",
	"--words", "foundry=Microsoft Foundry",
	"--words", "anthropic-aws=Claude Platform on AWS",
	"--words", "anthropic-google-cloud=Claude Platform on Google Cloud",
	"--words", "mantle=Bedrock Mantle",
	"--words", "vertex=Vertex AI",
	"--bridged", "openai-codex",
	"--bridged", "cerebras",
	"--bridged", "kilo",
	"--template", "{yolo.billing} · {yolo.setup}"
];

async function yoloStatusLineIsSet($: EngineInterface): Promise<boolean> {
	try {
		const settings = await $.settings.read();
		const statusLine = settings?.statusLine;
		if (!statusLine || typeof statusLine !== "object") {
			return false;
		}
		const command = (statusLine as { command?: unknown }).command;
		return typeof command === "string" && command.includes("yolo internal footer");
	} catch {
		return false;
	}
}

async function renderFacts($: EngineInterface): Promise<string> {
	try {
		const res = await $.process.run(["yolo", ...FOOTER_ARGS], {
			timeoutMs: 2000,
			stdin: "",
		});
		if (res.exitCode !== 0) {
			return "";
		}
		return res.stdout.trim();
	} catch {
		return "";
	}
}

function show($: EngineInterface, text: string | undefined): void {
	$.ui.status(text);
}

function formatStatus(model: string, effort: string, facts: string): string | undefined {
	if (!facts) {
		return undefined;
	}
	const parts: string[] = [];
	if (model) parts.push(model);
	if (effort) parts.push(effort);
	parts.push(facts);
	return parts.join(" · ");
}

export const register: Register = (on) => {
	let active = false;
	let facts = "";
	let model = "";
	let effort = "";

	on("session.start", async ($, e, next) => {
		active = false;
		facts = "";
		model = "";
		effort = "";

		if (!e.isInteractive) {
			return next(e);
		}
		if (await yoloStatusLineIsSet($)) {
			show($, undefined);
			return next(e);
		}
		const rendered = await renderFacts($);
		if (!rendered) {
			show($, undefined);
			return next(e);
		}

		facts = rendered;
		model = (await $.session.model()) ?? "";
		effort = "";
		active = true;
		show($, formatStatus(model, effort, facts));
		return next(e);
	});

	on("turn.step", async function* ($, e, next) {
		if (active && e.agentId === undefined) {
			const nextModel = e.model ?? "";
			const nextEffort = e.effort === undefined ? "" : String(e.effort);
			if (nextModel !== model || nextEffort !== effort) {
				model = nextModel;
				effort = nextEffort;
				show($, formatStatus(model, effort, facts));
			}
		}
		return yield* next(e);
	});

	on("classic.PostModelSwitch", async ($, e, next) => {
		if (active) {
			const nextModel = e.to_model ?? "";
			if (nextModel !== model || effort !== "") {
				model = nextModel;
				effort = "";
				show($, formatStatus(model, effort, facts));
			}
		}
		return next(e);
	});
};
