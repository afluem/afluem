import {
  Alert,
  Button,
  Card,
  EmptyState,
  Field,
  Input,
  PageHeader,
  Select,
  useToast,
} from "@afluem/react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CloudOff } from "lucide-react";
import { useEffect, useState } from "react";
import { api, type Brand } from "../api/index.ts";
import { failure } from "../infrastructure/copy.ts";
import { FONT_LABEL } from "../messaging/messaging-model.ts";
import { brandQuery } from "../queries.ts";

const FONTS = Object.keys(FONT_LABEL) as Brand["font"][];

function BrandForm({ saved }: { saved: Brand }) {
  const [brand, setBrand] = useState(saved);
  const queryClient = useQueryClient();
  const toast = useToast();
  const save = useMutation({
    mutationFn: () => api.putBrand(brand),
    onSuccess: (next) => {
      queryClient.setQueryData(brandQuery().queryKey, next);
      toast.add({ kind: "ok", title: "Brand saved" });
    },
  });
  const set = (changes: Partial<Brand>) => setBrand((b) => ({ ...b, ...changes }));
  const color = /^#[0-9a-fA-F]{6}$/.test(brand.primary_color);
  return (
    <form
      onSubmit={(event) => {
        event.preventDefault();
        save.mutate();
      }}
    >
      <Card title="Brand" padded>
        <div className="af-form">
          {save.isError ? (
            <Alert tone="fail" title="The brand was not saved.">
              {save.error.message}
            </Alert>
          ) : null}
          <Field label="Name" required>
            <Input
              required
              value={brand.name}
              onChange={(event) => set({ name: event.currentTarget.value })}
            />
          </Field>
          <Field label="Logo" help="The file name of the image at the top of every template">
            <Input
              mono
              value={brand.logo}
              onChange={(event) => set({ logo: event.currentTarget.value })}
            />
          </Field>
          <Field label="Primary color" error={color ? undefined : "Write it as #2451b3"}>
            <Input
              mono
              value={brand.primary_color}
              onChange={(event) => set({ primary_color: event.currentTarget.value })}
            />
          </Field>
          <Field label="Font">
            <Select
              value={brand.font}
              onChange={(event) => set({ font: event.currentTarget.value as Brand["font"] })}
            >
              {FONTS.map((f) => (
                <option key={f} value={f}>
                  {FONT_LABEL[f]}
                </option>
              ))}
            </Select>
          </Field>
          <Field label="Postal address" required help="Every footer carries it">
            <Input
              required
              value={brand.postal_address}
              onChange={(event) => set({ postal_address: event.currentTarget.value })}
            />
          </Field>
          <div>
            <Button variant="primary" type="submit" loading={save.isPending} disabled={!color}>
              Save brand
            </Button>
          </div>
        </div>
      </Card>
    </form>
  );
}

export function BrandSettingsPage() {
  const brand = useQuery(brandQuery());

  useEffect(() => {
    document.title = "Brand - afluem";
  }, []);

  return (
    <>
      <PageHeader crumbs="Settings" title="Brand" />
      {brand.isError && !brand.data ? (
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title="The brand did not load."
          description={failure(brand.error)}
        />
      ) : brand.data ? (
        <BrandForm saved={brand.data} />
      ) : (
        <Card title="Brand" padded aria-busy="true">
          <div className="h-64" />
        </Card>
      )}
    </>
  );
}
