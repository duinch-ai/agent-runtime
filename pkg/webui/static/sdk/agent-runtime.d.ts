export type AgentRuntimeId =
  | "claude-code-cli"
  | "codex-cli"
  | "opencode-cli"
  | "antigravity-cli"
  | `agent.${string}`;

export interface AgentUsageLimit {
  id: string;
  label?: string;
  usedPercent: number;
  windowMinutes?: number;
  resetsAt?: number;
}

export interface AgentRuntimeDiagnostic {
  code:
    | "not-installed"
    | "invalid-executable"
    | "runtime-incompatible"
    | "signed-out"
    | "probe-failed"
    | "models-unavailable";
  message: string;
  capability?: string;
  command?: string;
}

export interface RuntimeView {
  id: AgentRuntimeId;
  name: string;
  enabled: boolean;
  installed: boolean;
  binaryPath?: string;
  configuredBinaryPath?: string;
  binarySource?: string;
  version?: string;
  testedVersion?: string;
  auth: {
    status: "signed-in" | "signed-out" | "unknown";
    account?: string;
    billing: "subscription" | "api-key" | "provider" | "unknown";
  };
  permissionMode: string;
  permissionModes: string[];
  limits?: AgentUsageLimit[];
  diagnostics: AgentRuntimeDiagnostic[];
  loginCommand?: string;
  installUrl?: string;
  installCommand?: string;
  updateCommand?: string;
  defaultModel?: string;
  defaultReasoningLevel?: string;
  updateAvailable: boolean;
  isDefault: boolean;
  isPlugin: boolean;
  checkedAt?: string;
}

export interface AgentModel {
  provider: AgentRuntimeId;
  id: string;
  name: string;
  providerName: string;
  nativeReasoningLevels: string[];
  contextWindow?: number;
  standalone?: boolean;
}

export interface ModelSelection {
  runtime: AgentRuntimeId;
  model: string;
  reasoningLevel?: string;
}

export interface SidecarReadyPayload {
  url: string;
  token?: string;
  uiUrl: string;
  sdkUrl: string;
  pickerUrl: string;
  version: string;
}

export declare class AgentRuntimeClient {
  baseUrl: string;
  token: string;
  constructor(baseUrl?: string, options?: { token?: string });
  listRuntimes(recheck?: boolean): Promise<{
    runtimes: RuntimeView[];
    selection?: ModelSelection | null;
    host: { appName: string; os: string; arch: string };
  }>;
  updateRuntime(
    runtimeId: AgentRuntimeId,
    patch: { enabled?: boolean; permissionMode?: string; binaryPath?: string },
  ): Promise<RuntimeView>;
  setDefaultRuntime(runtimeId: AgentRuntimeId): Promise<{ defaultRuntime: AgentRuntimeId }>;
  getAllModels(recheck?: boolean): Promise<{
    models: AgentModel[];
    selection?: ModelSelection | null;
  }>;
  getRuntimeModels(
    runtimeId: AgentRuntimeId,
    recheck?: boolean,
  ): Promise<{
    models: AgentModel[];
    selection?: ModelSelection | null;
    runtime?: RuntimeView | null;
  }>;
  getSelection(): Promise<{ selection: ModelSelection | null }>;
  setSelection(selection: ModelSelection): Promise<{ selection: ModelSelection }>;
  registerAcpAgent(spec: {
    id: `agent.${string}`;
    name: string;
    binary: string;
    args?: string[];
    httpMcp?: boolean;
    loginCommand?: string;
  }): Promise<RuntimeView>;
  unregisterAcpAgent(runtimeId: `agent.${string}`): Promise<{ removed: AgentRuntimeId }>;
  installRuntime(
    runtimeId: AgentRuntimeId,
    action?: "install" | "update",
    onEvent?: (event: string, data: unknown) => void,
    signal?: AbortSignal,
  ): Promise<void>;
  testRuntime(
    runtimeId: AgentRuntimeId,
    options?: { model?: string; reasoningLevel?: string; prompt?: string },
    onEvent?: (event: string, data: unknown) => void,
    signal?: AbortSignal,
  ): Promise<void>;
}
