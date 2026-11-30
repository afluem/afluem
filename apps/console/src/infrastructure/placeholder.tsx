import type { Column } from "@afluem/react";

/** Rows of dashes in the shape of a table, so its first load does not move the page. */
export function placeholder<Row>(columns: Column<Row>[], count = 5) {
  return {
    columns: columns.map((c) => ({ ...c, cell: () => <span className="af-muted">-</span> })),
    rows: Array.from({ length: count }, (_, i) => i) as unknown as Row[],
    rowKey: (row: Row) => String(row),
    rowHref: undefined,
  };
}
