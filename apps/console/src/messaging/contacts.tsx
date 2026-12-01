import {
  Alert,
  Button,
  Checkbox,
  type Column,
  DataTable,
  Dialog,
  EmailInput,
  EmptyState,
  Field,
  FilterChip,
  Input,
  ListSearch,
  LoadMore,
  Menu,
  PageHeader,
  PageIcon,
  Status,
  Tabs,
  Toolbar,
  useLink,
  useToast,
} from "@afluem/react";
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Ban, CloudOff, Plus, Search, Upload } from "lucide-react";
import { type ReactNode, useEffect, useRef, useState } from "react";
import { api, type Contact, type ContactTopicLeft } from "../api/index.ts";
import { failure } from "../infrastructure/copy.ts";
import { formatCount } from "../infrastructure/metric-model.ts";
import { placeholder } from "../infrastructure/placeholder.tsx";
import { REASON_WORD, REASONS } from "../infrastructure/suppressions-model.ts";
import { contactsQuery, topicsQuery } from "../queries.ts";
import {
  CONTACT_IMPORT_PATH,
  CONTACT_STATUSES,
  type ContactsSearch,
  changeContactsSearch,
  contactPath,
  contactStatus,
  contactsHref,
  day,
  OUTCOME,
  STATUS_TAB,
} from "./contacts-model.ts";

const PAGE = 25;

const tabLabel = (word: string, count?: number) => (
  <>
    {word}
    {count ? <span className="af-count">{formatCount(count)}</span> : null}
  </>
);
const dash = <span className="af-muted">-</span>;

export function ContactStatusWord({ c }: { c: Pick<Contact, "status" | "suppression_reason"> }) {
  const s = contactStatus(c);
  return (
    <Status status={s.kind} icon={s.ban ? <Ban size={14} aria-hidden /> : undefined}>
      {s.word}
    </Status>
  );
}

const COLUMNS: Column<Contact>[] = [
  { id: "person", header: "Person", cell: (c) => c.name ?? c.email },
  { id: "email", header: "Email", width: 250, cell: (c) => c.email },
  {
    id: "topics",
    header: "Topics",
    width: 230,
    cell: (c) => (c.topics.length > 0 ? c.topics.join(", ") : dash),
  },
  { id: "status", header: "Status", width: 140, cell: (c) => <ContactStatusWord c={c} /> },
  {
    id: "added",
    header: "Added, UTC",
    width: 120,
    align: "end",
    mono: true,
    cell: (c) => day(c.created_at),
  },
  {
    id: "activity",
    header: "Last activity",
    width: 170,
    cell: (c) =>
      c.last_activity ? (
        <>
          {OUTCOME[c.last_activity].word}{" "}
          <span className="af-mono af-muted">{day(c.last_activity_at).slice(5)}</span>
        </>
      ) : (
        dash
      ),
  },
];

export function TopicChoices({
  topics,
  checked,
  onChange,
  left = [],
  label = "Topics",
  hideLabel = false,
}: {
  label?: string;
  hideLabel?: boolean;
  topics: string[];
  checked: string[];
  onChange: (next: string[]) => void;
  left?: ContactTopicLeft[];
}) {
  return (
    <fieldset className="af-choices">
      <legend className={hideLabel ? "af-sr" : "af-field-label"}>{label}</legend>
      {topics.map((topic) => {
        const gone = left.find((l) => l.topic === topic && !checked.includes(topic));
        return (
          <Checkbox
            key={topic}
            label={topic}
            hint={
              gone ? `Unsubscribed ${day(gone.left_at)}. Only they can subscribe again.` : undefined
            }
            disabled={gone !== undefined}
            checked={checked.includes(topic)}
            onChange={(event) =>
              onChange(
                event.currentTarget.checked
                  ? topics.filter((t) => t === topic || checked.includes(t))
                  : checked.filter((t) => t !== topic),
              )
            }
          />
        );
      })}
    </fieldset>
  );
}

function AddContact({ onAdded }: { onAdded: (id: string) => void }) {
  const [open, setOpen] = useState(false);
  const [email, setEmail] = useState("");
  const [name, setName] = useState("");
  const [picked, setPicked] = useState<string[]>([]);
  const first = useRef<HTMLInputElement>(null);
  const topics = useQuery(topicsQuery());
  const queryClient = useQueryClient();
  const toast = useToast();
  const add = useMutation({
    mutationFn: () =>
      api.createContact({ email, ...(name.trim() ? { name } : {}), topics: picked }),
    onSuccess: async (c) => {
      setOpen(false);
      setEmail("");
      setName("");
      setPicked([]);
      toast.add({ kind: "ok", title: `Added ${c.email}` });
      await queryClient.invalidateQueries({ queryKey: ["contacts"] });
      await queryClient.invalidateQueries({ queryKey: ["topics"] });
      onAdded(c.id);
    },
  });
  return (
    <Dialog.Root
      open={open}
      onOpenChange={(next) => {
        setOpen(next);
        if (!next) add.reset();
      }}
    >
      <Dialog.Trigger render={<Button />}>
        <Plus size={16} aria-hidden />
        Add contact
      </Dialog.Trigger>
      <Dialog.Popup initialFocus={first}>
        <form
          onSubmit={(event) => {
            event.preventDefault();
            add.mutate();
          }}
        >
          <Dialog.Body className="af-form">
            <Dialog.Title>Add contact</Dialog.Title>
            {add.isError ? (
              <Alert tone="fail" title="The contact was not added.">
                {add.error.message}
              </Alert>
            ) : null}
            <Field label="Email">
              <EmailInput ref={first} required value={email} onValueChange={setEmail} />
            </Field>
            <Field label="Name">
              <Input
                maxLength={200}
                value={name}
                onChange={(event) => setName(event.currentTarget.value)}
              />
            </Field>
            <TopicChoices
              topics={(topics.data?.data ?? []).map((t) => t.name)}
              checked={picked}
              onChange={setPicked}
            />
          </Dialog.Body>
          <Dialog.Footer>
            <Dialog.Close render={<Button />}>Cancel</Dialog.Close>
            <Button variant="primary" type="submit" loading={add.isPending}>
              Add contact
            </Button>
          </Dialog.Footer>
        </form>
      </Dialog.Popup>
    </Dialog.Root>
  );
}

export interface ContactsProps {
  search: ContactsSearch;
  onSearchChange: (next: ContactsSearch) => void;
  onNavigate: (href: string) => void;
}

export function Contacts({ search, onSearchChange, onNavigate }: ContactsProps) {
  const wanted = search.page ?? 1;
  const go = (changes: Partial<ContactsSearch>) =>
    onSearchChange(changeContactsSearch(search, changes));
  const link = useLink();
  const topics = useQuery(topicsQuery());
  const list = useInfiniteQuery(
    contactsQuery({
      q: search.q,
      topic: search.topic,
      status: search.status ? [search.status] : undefined,
      reason: search.reason,
    }),
  );
  const { data, hasNextPage, isFetchingNextPage, isPlaceholderData, fetchNextPage } = list;
  const loaded = data?.pages.length ?? 0;

  useEffect(() => {
    if (data && !isPlaceholderData && loaded < wanted && hasNextPage && !isFetchingNextPage)
      void fetchNextPage();
  }, [data, isPlaceholderData, loaded, wanted, hasNextPage, isFetchingNextPage, fetchNextPage]);

  useEffect(() => {
    document.title = "Contacts - afluem";
  }, []);

  const rows = data?.pages.flatMap((p) => p.data).slice(0, wanted * PAGE) ?? [];
  const first = data?.pages[0];
  const counts = first?.counts;
  const total = first?.total ?? 0;
  const base = { q: search.q, topic: search.topic };
  const header = (
    <PageHeader
      crumbs="Messaging"
      title="Contacts"
      count={counts && !search.q && !search.topic ? formatCount(counts.all) : undefined}
      actions={
        <>
          <AddContact onAdded={(id) => onNavigate(contactPath(id))} />
          <Button
            variant="primary"
            render={(props) => link({ ...props, href: CONTACT_IMPORT_PATH })}
          >
            <Upload size={16} aria-hidden />
            Import
          </Button>
        </>
      }
    />
  );

  if (list.isError && !data) {
    return (
      <>
        {header}
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title="Contacts did not load."
          description={failure(list.error)}
        />
      </>
    );
  }

  let empty: ReactNode;
  if (data) {
    empty =
      search.q || search.topic || search.status ? (
        <EmptyState
          icon={<Search size={16} aria-hidden />}
          title={
            search.q ? `No contact matches "${search.q}".` : "No contact matches these filters."
          }
        />
      ) : (
        <EmptyState icon={<PageIcon name="people" />} title="No contacts yet." />
      );
  }

  return (
    <>
      {header}
      <Tabs
        label="Contacts"
        current={search.status ?? "all"}
        tabs={[
          { id: "all", label: tabLabel("All", counts?.all), href: contactsHref(base) },
          ...CONTACT_STATUSES.map((status) => ({
            id: status,
            label: tabLabel(STATUS_TAB[status], counts?.[status]),
            href: contactsHref({ ...base, status }),
          })),
        ]}
      />
      <Toolbar>
        <ListSearch
          value={search.q ?? ""}
          onSearch={(q) => go({ q })}
          label="Search name or email"
        />
        {search.topic ? (
          <FilterChip
            label="Topic"
            value={search.topic}
            onRemove={() => go({ topic: undefined })}
          />
        ) : (
          <Menu.Root>
            <Menu.Trigger render={<FilterChip label="Topic" />} />
            <Menu.Popup align="start">
              {(topics.data?.data ?? []).map((t) => (
                <Menu.Item key={t.id} onClick={() => go({ topic: t.name })}>
                  {t.name}
                </Menu.Item>
              ))}
            </Menu.Popup>
          </Menu.Root>
        )}
        {search.status !== "suppressed" ? null : search.reason ? (
          <FilterChip
            label="Reason"
            value={search.reason.map((r) => REASON_WORD[r]).join(" or ")}
            onRemove={() => go({ reason: undefined })}
          />
        ) : (
          <Menu.Root>
            <Menu.Trigger render={<FilterChip label="Reason" />} />
            <Menu.Popup align="start">
              {REASONS.filter((r) => r !== "unsubscribe").map((r) => (
                <Menu.Item key={r} onClick={() => go({ reason: [r] })}>
                  {REASON_WORD[r]}
                </Menu.Item>
              ))}
            </Menu.Popup>
          </Menu.Root>
        )}
      </Toolbar>
      <DataTable
        label="Contacts"
        columns={COLUMNS}
        rows={rows}
        rowKey={(c) => c.id}
        rowHref={(c) => contactPath(c.id)}
        rowNavigation
        pending={isPlaceholderData}
        {...(data ? {} : placeholder(COLUMNS, PAGE))}
        empty={empty}
        footer={
          data && total > 0 ? (
            <LoadMore
              shown={rows.length}
              total={total}
              step={PAGE}
              loading={isFetchingNextPage || (loaded < wanted && hasNextPage)}
              onLoadMore={() => go({ page: wanted + 1 })}
            />
          ) : undefined
        }
      />
    </>
  );
}
