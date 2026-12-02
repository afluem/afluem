export const SETTINGS_PATH = "/settings";
export const INSTANCE_SETTINGS_PATH = `${SETTINGS_PATH}/instance`;
export const SENDING_LIMITS_PATH = `${SETTINGS_PATH}/sending-limits`;
export const BRAND_SETTINGS_PATH = `${SETTINGS_PATH}/brand`;
export const PROVIDERS_SETTINGS_PATH = `${SETTINGS_PATH}/providers`;
export const API_KEYS_SETTINGS_PATH = `${SETTINGS_PATH}/api-keys`;
export const SIGN_UP_SETTINGS_PATH = `${SETTINGS_PATH}/sign-up`;

export const duration = (seconds: number) => {
  if (seconds % 86_400 === 0) return `${seconds / 86_400} ${seconds === 86_400 ? "day" : "days"}`;
  if (seconds % 3600 === 0) return `${seconds / 3600} h`;
  return `${Math.round(seconds / 60)} min`;
};

export const megabytes = (bytes: number) => `${Math.round(bytes / 1_000_000)} MB`;

export const day = (iso: string) => iso.slice(0, 10);
