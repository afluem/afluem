import { ApiError } from "../errors.ts";
import type { Brand } from "../types.ts";

const INITIAL: Brand = {
  name: "Acme",
  logo: "acme-logo.png",
  primary_color: "#2451b3",
  font: "helvetica",
  postal_address: "100 Example Street, Springfield",
};

let brand: Brand = { ...INITIAL };

export const getBrand = (): Brand => ({ ...brand });

export function putBrand(next: Brand): Brand {
  if (!next.name.trim()) throw new ApiError(400, "name is required");
  if (!next.postal_address.trim()) throw new ApiError(400, "postal_address is required");
  if (!/^#[0-9a-fA-F]{6}$/.test(next.primary_color)) {
    throw new ApiError(400, "primary_color must be a hex color such as #2451b3");
  }
  brand = {
    ...next,
    name: next.name.trim(),
    logo: next.logo.trim(),
    postal_address: next.postal_address.trim(),
  };
  return getBrand();
}

export function resetBrand() {
  brand = { ...INITIAL };
}
