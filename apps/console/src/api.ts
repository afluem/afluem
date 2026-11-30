import { createAfluemClient } from "@afluem/api-client";

export const api = createAfluemClient(window.location.origin);
