import { EditorBlock, EditorRow, EmailMeta, TemplateEditor } from "@afluem/react";
import type { Brand, NewsletterBlock, NewsletterDetail } from "../api/index.ts";
import { FONT_STACK, footerText } from "./messaging-model.ts";

export const SURFACE = "#ffffff";
export const INK = "#1f2328";

const TEXT = { margin: 0, fontSize: 15, lineHeight: "23px" } as const;

export function BlockView({ block, brand }: { block: NewsletterBlock; brand?: Brand }) {
  const color = brand?.primary_color ?? INK;
  switch (block.kind) {
    case "heading":
      return <h3 style={{ margin: 0, fontSize: 24, lineHeight: "30px" }}>{block.text}</h3>;
    case "image":
      return (
        <div
          style={{ padding: "48px 16px", background: "#eef0f3", textAlign: "center", fontSize: 13 }}
        >
          {`Image: ${block.title ?? ""}`}
        </div>
      );
    case "button":
      return (
        <p style={TEXT}>
          <a
            href={block.href}
            style={{
              display: "inline-block",
              padding: "10px 18px",
              background: color,
              color: SURFACE,
              borderRadius: 4,
              textDecoration: "none",
            }}
          >
            {block.text}
          </a>
        </p>
      );
    case "bar":
      return <div style={{ height: 6, background: color }} />;
    case "item":
    case "columns":
      return (
        <p style={TEXT}>
          <b>{block.title}</b> {block.text}
        </p>
      );
    case "date":
      return (
        <p style={TEXT}>
          <b>{block.text}</b>
        </p>
      );
    default:
      return <p style={TEXT}>{block.text}</p>;
  }
}

function Plain({ children }: { children: React.ReactNode }) {
  return (
    <div className="af-editor-row">
      <span />
      <EditorBlock>{children}</EditorBlock>
    </div>
  );
}

export function LogoRow({ brand }: { brand?: Brand }) {
  return (
    <Plain>
      <b style={{ color: brand?.primary_color, fontFamily: brand ? FONT_STACK[brand.font] : "" }}>
        {brand?.name ?? "-"}
      </b>
    </Plain>
  );
}

export function FooterRow({ brand, topic }: { brand?: Brand; topic: string }) {
  return (
    <Plain>
      <small>{brand ? footerText(brand, topic) : "-"}</small>
    </Plain>
  );
}

export function EmailEditor({ n, brand }: { n: NewsletterDetail; brand?: Brand }) {
  return (
    <TemplateEditor
      surface={SURFACE}
      ink={INK}
      style={brand ? { fontFamily: FONT_STACK[brand.font] } : undefined}
    >
      <EditorRow by={n.edited_by ?? n.drafted_by}>
        <EmailMeta
          subject={n.subject || "-"}
          preview={n.preview_text || undefined}
          from={`${brand?.name ?? ""} <${n.from}>`.trim()}
        />
      </EditorRow>
      <LogoRow brand={brand} />
      {n.blocks.map((b) => (
        <EditorRow key={b.id} by={b.by}>
          <EditorBlock>
            <BlockView block={b} brand={brand} />
          </EditorBlock>
        </EditorRow>
      ))}
      <FooterRow brand={brand} topic={n.topic} />
    </TemplateEditor>
  );
}

export function EmailView({ n, brand }: { n: NewsletterDetail; brand?: Brand }) {
  return (
    <div style={brand ? { fontFamily: FONT_STACK[brand.font] } : undefined}>
      <p>
        <b style={{ color: brand?.primary_color }}>{brand?.name}</b>
      </p>
      {n.blocks.map((b) => (
        <BlockView key={b.id} block={b} brand={brand} />
      ))}
      <p>
        <small>{brand ? footerText(brand, n.topic) : ""}</small>
      </p>
    </div>
  );
}
