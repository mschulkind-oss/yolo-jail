const BRIDGE_URL_ENV = "YOLO_PI_COPILOT_BRIDGE_URL";
const BRIDGE_TOKEN_ENV = "YOLO_SERVICE_WIRE_BRIDGE_TOKEN";

const LOGIN_GUIDANCE =
	"GitHub Copilot authentication is managed by yolo on the host. " +
	"Run `yolo copilot-auth login` to authenticate with GitHub, or " +
	"`yolo copilot-auth import` to adopt an existing pi login.";

export function formatLoginRequiredError(error) {
	const detail =
		typeof error === "string"
			? error
			: error && typeof error === "object"
				? error.error?.message || error.message || JSON.stringify(error)
				: String(error ?? "");
	const code =
		error && typeof error === "object" ? error.error?.code || error.code : undefined;
	if (code === "login_required" || /login_required/i.test(detail)) {
		if (detail.includes("yolo copilot-auth login") && detail.includes("yolo copilot-auth import")) {
			return detail;
		}
		return `${LOGIN_GUIDANCE}${detail ? ` (${detail})` : ""}`;
	}
	return detail || LOGIN_GUIDANCE;
}

export default function (pi) {
	const bridgeUrl = process.env[BRIDGE_URL_ENV]?.trim();
	const bridgeToken = process.env[BRIDGE_TOKEN_ENV]?.trim();
	if (!bridgeUrl || !bridgeToken) {
		return;
	}

	pi.registerProvider("github-copilot", {
		baseUrl: bridgeUrl,
		apiKey: bridgeToken,
		oauth: {
			name: "GitHub Copilot (yolo wire-bridge)",
			isSubscription: true,
			async login() {
				throw new Error(LOGIN_GUIDANCE);
			},
			async refreshToken() {
				return {
					refresh: "yolo-wire-bridge",
					access: bridgeToken,
					expires: Date.now() + 365 * 24 * 60 * 60 * 1000,
				};
			},
			getApiKey() {
				return bridgeToken;
			},
		},
	});
}
