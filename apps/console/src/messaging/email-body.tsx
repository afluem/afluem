import { Block, FONT_STACK, renderNewsletter } from "@afluem/email";
import { EditorBlock, EditorRow, EmailMeta, TemplateEditor } from "@afluem/react";
import { tokens } from "@afluem/tokens";
import { skipToken, useQuery } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import type { Brand, NewsletterDetail } from "../api/index.ts";
import { emailBrand, emailProps, footerText } from "./messaging-model.ts";

export const SURFACE = tokens.base.email.color.paper;
export const INK = tokens.base.email.color.ink;

export function useRenderedEmail(n: NewsletterDetail, brand?: Brand) {
  return useQuery({
    queryKey: ["newsletters", n.id, "email", n.version, brand],
    queryFn: brand ? () => renderNewsletter(emailProps(n, brand)) : skipToken,
  });
}

function FooterRow({ brand, topic }: { brand?: Brand; topic: string }) {
  return (
    <div className="af-editor-row">
      <span />
      <EditorBlock>
        <small>{brand ? footerText(brand, topic) : "-"}</small>
      </EditorBlock>
    </div>
  );
}

export type EditableEmail = Pick<
  NewsletterDetail,
  "subject" | "preview_text" | "from" | "blocks" | "topic" | "drafted_by" | "edited_by"
>;

export function EmailEditor({ n, brand }: { n: EditableEmail; brand?: Brand }) {
  const email = brand ? emailBrand(brand) : undefined;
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
      {n.blocks.map((b) => (
        <EditorRow key={b.id} by={b.by}>
          <EditorBlock>{email ? <Block block={b} brand={email} level={2} /> : null}</EditorBlock>
        </EditorRow>
      ))}
      <FooterRow brand={brand} topic={n.topic} />
    </TemplateEditor>
  );
}

export function EmailFrame({ html, title }: { html: string; title: string }) {
  const ref = useRef<HTMLIFrameElement>(null);
  const [height, setHeight] = useState(640);
  useEffect(() => {
    const frame = ref.current;
    if (!frame) return;
    const resize = () => {
      const doc = frame.contentDocument;
      if (doc?.body?.childElementCount) setHeight(doc.documentElement.offsetHeight);
    };
    frame.addEventListener("load", resize);
    resize();
    return () => frame.removeEventListener("load", resize);
  }, []);
  return (
    <iframe
      ref={ref}
      title={title}
      srcDoc={html}
      sandbox="allow-same-origin"
      style={{ display: "block", width: "100%", height, border: 0 }}
    />
  );
}
