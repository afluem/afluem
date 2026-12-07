import { ApiError } from "../errors.ts";
import type {
  AuthState,
  LogInRequest,
  SignUpCode,
  SignUpPending,
  SignUpRequest,
  SignUpSettings,
  SignUpSettingsUpdate,
  User,
} from "../types.ts";

const ANA: User = {
  id: "00000001-0000-7000-8000-0000000000e1",
  email: "ana@example.com",
  name: "Ana Souza",
  role: "admin",
  created_at: "2026-03-03T13:00:00Z",
};

const PASSWORD = "correct horse battery";

/** The code the mock emails; the mock has no inbox to read it from. */
export const MOCK_CODE = "246810";

const SENDING_DOMAINS = ["example.com", "news.example.com"];

let signedIn = true;
let providers: AuthState["providers"] = [];
let user = ANA;
let domains = ["example.com"];
let sender = "accounts@example.com";
const pending = new Map<string, SignUpRequest>();

const domainOf = (email: string) => email.slice(email.lastIndexOf("@") + 1);

export const authState = (): AuthState => ({
  setup_required: false,
  signup_open: domains.length > 0 && sender !== "",
  providers,
});

/** Shows the provider buttons, as on an instance with OAuth apps configured. */
export function setProviders(next: AuthState["providers"]) {
  providers = next;
}

export function me(): User {
  if (!signedIn) throw new ApiError(401, "sign in to use the API");
  return user;
}

export function logIn(request: LogInRequest): User {
  if (request.email.trim().toLowerCase() !== ANA.email || request.password !== PASSWORD)
    throw new ApiError(401, "the email or the password is wrong");
  signedIn = true;
  user = ANA;
  return ANA;
}

export function signUp(request: SignUpRequest): SignUpPending {
  const email = request.email.trim().toLowerCase();
  if (!authState().signup_open || !domains.includes(domainOf(email)))
    throw new ApiError(
      403,
      `sign up is closed to ${domainOf(email)}; ask the admin of this instance to allow the domain`,
    );
  if (request.password.length < 12)
    throw new ApiError(400, "a password must be 12 to 256 characters");
  pending.set(email, request);
  return { email, expires_at: new Date(Date.now() + 15 * 60_000).toISOString() };
}

export function verifySignUp(request: SignUpCode): User {
  const email = request.email.trim().toLowerCase();
  const started = pending.get(email);
  if (!started || request.code !== MOCK_CODE)
    throw new ApiError(400, "the code is wrong or has expired; ask for a new one");
  pending.delete(email);
  user = {
    id: "00000002-0000-7000-8000-0000000000e1",
    email,
    name: started.name || email.slice(0, email.indexOf("@")),
    role: "member",
    created_at: new Date().toISOString(),
  };
  signedIn = true;
  return user;
}

const settings = (): SignUpSettings =>
  sender === ""
    ? {
        allowed_domains: [...domains],
        can_send: false,
        blocker: "choose the address the codes come from",
      }
    : { allowed_domains: [...domains], sender, can_send: true };

export const getSignUpSettings = () => settings();

export function updateSignUpSettings(request: SignUpSettingsUpdate): SignUpSettings {
  if (user.role !== "admin") throw new ApiError(403, "only the admin may change who signs up");
  const names = request.allowed_domains.map((d) => d.trim().toLowerCase().replace(/\.$/, ""));
  const bad = names.find((d) => !/^([a-z0-9-]+\.)+[a-z]{2,}$/.test(d));
  if (bad !== undefined)
    throw new ApiError(400, `${bad} is not a domain name, such as example.com`);
  const next = request.sender.trim();
  if (next !== "" && !SENDING_DOMAINS.includes(domainOf(next).toLowerCase()))
    throw new ApiError(
      422,
      `the sender's domain ${domainOf(next)} is not a sending domain; add it on Domains`,
    );
  domains = [...new Set(names)].sort();
  sender = next;
  return settings();
}

export function logOut(): void {
  signedIn = false;
}

export function resetAuth() {
  signedIn = true;
  providers = [];
  user = ANA;
  domains = ["example.com"];
  sender = "accounts@example.com";
  pending.clear();
}
