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
  activeProfileId?: string;
  activeProfileLabel?: string;
  profilesCount: number;
  profiles?: AgentLoginProfile[];
  supportsVault: boolean;
  limits?: AgentUsageLimit[];
  diagnostics: AgentRuntimeDiagnostic[];
  loginCommand?: string;
  effectiveLoginCommand?: string;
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

export interface AgentLoginProfile {
  id: string;
  runtime: AgentRuntimeId;
  label: string;
  account?: string;
  billing?: "subscription" | "api-key" | "provider" | "unknown";
  authStatus?: "signed-in" | "signed-out" | "unknown";
  configDir?: string;
  hasSnapshot?: boolean;
  linked?: boolean;
  limits?: AgentUsageLimit[];
  limitsCheckedAt?: string;
  envKeys?: string[];
  loginCommand?: string;
  active?: boolean;
  createdAt: string;
  lastUsedAt?: string;
  lastLoginAt?: string;
}

export type AgentLoginEventType =
  | "profile-created"
  | "profile-captured"
  | "profile-switched"
  | "profile-deleted"
  | "signed-in"
  | "signed-out"
  | "login-attempt";

export interface AgentLoginHistoryEntry {
  id: string;
  runtime: AgentRuntimeId;
  profileId?: string;
  profileName?: string;
  event: AgentLoginEventType;
  authStatus?: "signed-in" | "signed-out" | "unknown";
  account?: string;
  billing?: "subscription" | "api-key" | "provider" | "unknown";
  timestamp: string;
  note?: string;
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
  appId: string;
  constructor(baseUrl?: string, options?: { token?: string; appId?: string });
  listRuntimes(recheck?: boolean): Promise<{
    runtimes: RuntimeView[];
    selection?: ModelSelection | null;
    host: { appName: string; os: string; arch: string; scopedApp?: string; allowToggle: boolean };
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
  listProfiles(
    runtimeId: AgentRuntimeId,
    options?: { refresh?: boolean },
  ): Promise<{
    runtime: AgentRuntimeId;
    activeProfileId: string;
    systemLabel?: string;
    systemLimits?: AgentUsageLimit[];
    supportsVault?: boolean;
    systemLoginCommand?: string;
    profiles: AgentLoginProfile[];
  }>;
  createProfile(
    runtimeId: AgentRuntimeId,
    options: { label: string; env?: Record<string, string>; activate?: boolean },
  ): Promise<{
    profile: AgentLoginProfile;
    profiles: AgentLoginProfile[];
    runtime?: RuntimeView | null;
  }>;
  captureProfile(
    runtimeId: AgentRuntimeId,
    options?: { label?: string; activate?: boolean },
  ): Promise<{
    profile: AgentLoginProfile;
    created: boolean;
    profiles: AgentLoginProfile[];
    runtime?: RuntimeView | null;
  }>;
  updateProfile(
    runtimeId: AgentRuntimeId,
    profileId: string,
    patch: { label?: string; env?: Record<string, string> },
  ): Promise<{ profile: AgentLoginProfile; profiles: AgentLoginProfile[] }>;
  deleteProfile(
    runtimeId: AgentRuntimeId,
    profileId: string,
  ): Promise<{
    removed: string;
    profiles: AgentLoginProfile[];
    runtime: RuntimeView;
  }>;
  switchProfile(
    runtimeId: AgentRuntimeId,
    profileId: string,
  ): Promise<{
    activeProfileId: string;
    profiles: AgentLoginProfile[];
    runtime: RuntimeView;
  }>;
  logoutProfile(
    runtimeId: AgentRuntimeId,
    profileId: string,
  ): Promise<{
    loggedOut: string;
    profiles: AgentLoginProfile[];
    runtime: RuntimeView;
  }>;
  loginRuntime(
    runtimeId: AgentRuntimeId,
    options?: { profileId?: string },
    onEvent?: (event: string, data: unknown) => void,
    signal?: AbortSignal,
  ): Promise<void>;
  sendLoginInput(loginId: string, input: string): Promise<{ sent: boolean }>;
  getLoginHistory(
    runtimeId?: AgentRuntimeId | "",
    limit?: number,
  ): Promise<{ history: AgentLoginHistoryEntry[] }>;
  clearLoginHistory(runtimeId?: AgentRuntimeId | ""): Promise<{ cleared: boolean }>;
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
