import {
  Button,
  Card,
  CodeBlock,
  type Column,
  DataTable,
  Dialog,
  EmptyState,
  ItemList,
  KeyValue,
  LoadMore,
  PageHeader,
  Tabs,
  Toolbar,
  useToast,
} from "@afluem/react";
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CloudOff, MessageSquareText } from "lucide-react";
import { api, type McpClient, type User } from "../api/index.ts";
import { currentScenario } from "../api/scenario.ts";
import { errorText, failure } from "../infrastructure/copy.ts";
import { stamp } from "../infrastructure/messages-model.ts";
import { dash, placeholder } from "../infrastructure/placeholder.tsx";
import { mcpClientsQuery, meQuery, PAGE_SIZE, useWantedPages } from "../queries.ts";
import { useTitle } from "../title.ts";
import { type McpSearch, mcpClientHref, mcpGuides, mcpUrl, TEST_PROMPTS } from "./mcp-model.ts";

function DisconnectMcpClient({ client }: { client: McpClient }) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const disconnect = useMutation({
    mutationFn: () => api.disconnectMcpClient(client.id),
    onSuccess: () => {
      toast.add({ kind: "ok", title: `Disconnected ${client.name}` });
      return queryClient.invalidateQueries({ queryKey: ["mcp-clients"] });
    },
    onError: (error: Error) =>
      toast.add({
        kind: "fail",
        title: "The client was not disconnected.",
        description: errorText(error),
      }),
  });
  return (
    <Dialog.Root>
      <Dialog.Trigger render={<Button size="sm" variant="ghost" loading={disconnect.isPending} />}>
        Disconnect
      </Dialog.Trigger>
      <Dialog.Popup>
        <Dialog.Body>
          <Dialog.Title>{`Disconnect ${client.name}?`}</Dialog.Title>
          <Dialog.Description>
            {`Its next request to /mcp gets 401, and ${client.authorized_by} must authorize it again to reconnect.`}
          </Dialog.Description>
        </Dialog.Body>
        <Dialog.Footer>
          <Dialog.Close render={<Button />}>Cancel</Dialog.Close>
          <Dialog.Close render={<Button variant="danger" onClick={() => disconnect.mutate()} />}>
            Disconnect client
          </Dialog.Close>
        </Dialog.Footer>
      </Dialog.Popup>
    </Dialog.Root>
  );
}

const canDisconnect = (client: McpClient, me?: User) =>
  me?.role === "admin" || me?.email === client.authorized_by;

const columns = (me?: User): Column<McpClient>[] => [
  { id: "name", header: "Client", width: 180, cell: (c) => c.name },
  { id: "by", header: "Authorized by", width: 240, mono: true, cell: (c) => c.authorized_by },
  {
    id: "created",
    header: "Connected, UTC",
    width: 150,
    mono: true,
    cell: (c) => stamp(c.created_at),
  },
  {
    id: "used",
    header: "Last used, UTC",
    width: 150,
    mono: true,
    cell: (c) => (c.last_used_at ? stamp(c.last_used_at) : "Never"),
  },
  {
    id: "actions",
    header: "",
    align: "end",
    cell: (c) => (canDisconnect(c, me) ? <DisconnectMcpClient client={c} /> : dash),
  },
];

/** The MCP server: how each client connects over OAuth, and the clients connected. */
export function McpSettingsPage({
  search,
  onSearchChange,
}: {
  search: McpSearch;
  onSearchChange: (next: McpSearch) => void;
}) {
  const wanted = search.page ?? 1;
  const list = useInfiniteQuery(mcpClientsQuery());
  const { rows, total, more } = useWantedPages(list, wanted);
  const me = useQuery(meQuery()).data;
  const url = mcpUrl(window.location.origin);
  const guides = mcpGuides(url);
  const current = search.client ?? "claude-code";
  const guide = guides.find((g) => g.id === current) ?? guides[0];
  const scenario = currentScenario();
  const cols = columns(me);

  useTitle("MCP");

  return (
    <>
      <PageHeader crumbs="Settings" title="MCP" />
      <Card title="Server" padded>
        <KeyValue
          items={[
            { label: "URL", value: url, mono: true, copy: true },
            { label: "Sign in", value: "OAuth, in the browser" },
          ]}
        />
      </Card>
      <Card title="Connect a client" padded>
        <div className="af-stack">
          <Tabs
            label="Client"
            current={guide?.id ?? current}
            tabs={guides.map((g) => ({
              id: g.id,
              label: g.label,
              href: mcpClientHref(g.id, scenario),
            }))}
          />
          <ol className="af-stack" aria-label={`Connect ${guide?.label}`}>
            {guide?.steps.map((step, i) => (
              <li key={step.title} className="af-stack">
                <ItemList
                  items={[
                    {
                      id: step.title,
                      lead: <span className="af-mono">{i + 1}</span>,
                      title: step.title,
                      detail: step.detail,
                    },
                  ]}
                />
                {step.code ? (
                  <CodeBlock title={step.code.title} code={step.code.code} copy />
                ) : null}
              </li>
            ))}
          </ol>
        </div>
      </Card>
      <Card title="Test the connection">
        <ItemList
          items={TEST_PROMPTS.map((prompt) => ({
            id: prompt,
            lead: <MessageSquareText size={16} aria-hidden />,
            title: prompt,
          }))}
        />
      </Card>
      <section className="af-stack" aria-labelledby="clients-heading">
        <Toolbar>
          <h2 id="clients-heading">Connected clients</h2>
        </Toolbar>
        {list.isError && !list.data ? (
          <EmptyState
            icon={<CloudOff size={16} aria-hidden />}
            title="The clients did not load."
            description={failure(list.error)}
          />
        ) : (
          <DataTable
            label="Connected clients"
            columns={cols}
            rows={rows}
            rowKey={(row) => row.id}
            empty="No client connected yet."
            {...(list.data ? {} : placeholder(cols, 3))}
            footer={
              list.data && total > PAGE_SIZE ? (
                <LoadMore
                  {...more}
                  onLoadMore={() => onSearchChange({ ...search, page: wanted + 1 })}
                />
              ) : undefined
            }
          />
        )}
      </section>
    </>
  );
}
