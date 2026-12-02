import { ApiError } from "../errors.ts";
import type { AuthState, LogInRequest, SignUpRequest, User } from "../types.ts";

const ANA: User = {
  id: "usr_01",
  email: "ana@example.com",
  name: "Ana Souza",
  role: "admin",
  created_at: "2026-03-03T13:00:00Z",
};

const PASSWORD = "correct horse battery";

let signedIn = true;

export const authState = (): AuthState => ({ setup_required: false, providers: [] });

export function me(): User {
  if (!signedIn) throw new ApiError(401, "sign in to use the API");
  return ANA;
}

export function logIn(request: LogInRequest): User {
  if (request.email.trim().toLowerCase() !== ANA.email || request.password !== PASSWORD)
    throw new ApiError(401, "the email or the password is wrong");
  signedIn = true;
  return ANA;
}

export function signUp(_request: SignUpRequest): User {
  throw new ApiError(403, "sign up is closed: this instance already has an admin");
}

export function logOut(): void {
  signedIn = false;
}

export function resetAuth() {
  signedIn = true;
}
