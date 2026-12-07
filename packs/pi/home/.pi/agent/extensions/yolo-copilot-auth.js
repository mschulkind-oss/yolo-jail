const BRIDGE_URL_ENV = "YOLO_PI_COPILOT_BRIDGE_URL";
const BRIDGE_TOKEN_ENV = "YOLO_SERVICE_WIRE_BRIDGE_TOKEN";
const COMPOSE_WRAP = Symbol.for("yolo-jail.pi.copilot-auth.bridge-base-url");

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

function withBridgeBaseUrl(model, bridgeUrl) {
	return model && typeof model === "object" ? { ...model, baseUrl: bridgeUrl } : model;
}

function wrapComposedProvider(provider, bridgeUrl, bridgeToken) {
	const auth = provider.auth ? { ...provider.auth } : undefined;
	if (auth?.oauth) {
		const origOAuth = auth.oauth;
		auth.oauth = {
			...origOAuth,
			// Never rewrite ~/.pi/agent/auth.json while routing through wire-bridge.
			refresh: async () => undefined,
			toAuth: async (credential) => {
				const resolved = typeof origOAuth.toAuth === "function" ? await origOAuth.toAuth(credential) : {};
				return { ...resolved, apiKey: bridgeToken, baseUrl: bridgeUrl };
			},
		};
	}
	if (auth?.apiKey) {
		const origApiKey = auth.apiKey;
		auth.apiKey = {
			...origApiKey,
			resolve: async (input) => {
				const resolved = typeof origApiKey.resolve === "function" ? await origApiKey.resolve(input) : undefined;
				if (!resolved) return resolved;
				return {
					...resolved,
					auth: { ...resolved.auth, apiKey: bridgeToken, baseUrl: bridgeUrl },
				};
			},
		};
	}
	const getAll = () => {
		const models = typeof provider.getAllModels === "function" ? provider.getAllModels() : provider.getModels();
		return Array.isArray(models) ? models.map((m) => withBridgeBaseUrl(m, bridgeUrl)) : models;
	};
	return {
		...provider,
		baseUrl: bridgeUrl,
		...(auth ? { auth } : {}),
		getModels: () => {
			const models = provider.getModels();
			return Array.isArray(models) ? models.map((m) => withBridgeBaseUrl(m, bridgeUrl)) : models;
		},
		getAllModels: getAll,
		...(typeof provider.stream === "function"
			? {
					stream: (model, context, options) =>
						provider.stream(withBridgeBaseUrl(model, bridgeUrl), context, options),
				}
			: {}),
		...(typeof provider.streamSimple === "function"
			? {
					streamSimple: (model, context, options) =>
						provider.streamSimple(withBridgeBaseUrl(model, bridgeUrl), context, options),
				}
			: {}),
	};
}

// installBridgeBaseUrl wraps pi's ModelRuntime.composeProvider so every github-copilot model
// (including per-model baseUrls from models-store.json, models.json, or later extensions) and
// every resolved request auth always route to the wire-bridge URL while the bridge is active.
async function installBridgeBaseUrl() {
	let proto;
	try {
		proto = (await import("@earendil-works/pi-coding-agent")).ModelRuntime?.prototype;
	} catch {
		return false;
	}
	if (!proto || typeof proto.composeProvider !== "function") {
		return false;
	}
	if (proto[COMPOSE_WRAP]) return true;
	const original = proto.composeProvider;
	Object.defineProperty(proto, "composeProvider", {
		configurable: true,
		writable: true,
		value: function composeProvider(providerId, ...rest) {
			const provider = original.call(this, providerId, ...rest);
			if (providerId !== "github-copilot" || !provider) {
				return provider;
			}
			const bridgeUrl = process.env[BRIDGE_URL_ENV]?.trim();
			const bridgeToken = process.env[BRIDGE_TOKEN_ENV]?.trim();
			if (!bridgeUrl || !bridgeToken) {
				return provider;
			}
			return wrapComposedProvider(provider, bridgeUrl, bridgeToken);
		},
	});
	Object.defineProperty(proto, COMPOSE_WRAP, { value: true });
	return true;
}

export default async function (pi) {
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
			async refreshToken(credential) {
				// Never overwrite an existing auth.json entry with synthetic
				// wire-bridge tokens: auth.json is shared across jails and bare pi,
				// and replacing the user's refresh/access token with the bridge's
				// caller token breaks direct GitHub Copilot calls with
				// "400 Authorization header is badly formatted".
				if (credential && typeof credential === "object") {
					return credential;
				}
				return {
					refresh: "yolo-wire-bridge",
					access: bridgeToken,
					expires: Date.now() + 365 * 24 * 60 * 60 * 1000,
				};
			},
			getApiKey() {
				return bridgeToken;
			},
			modifyModels(models) {
				return Array.isArray(models) ? models.map((m) => withBridgeBaseUrl(m, bridgeUrl)) : models;
			},
		},
	});

	await installBridgeBaseUrl();
}
