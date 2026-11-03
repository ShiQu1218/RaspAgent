import { useState, type ReactElement, type ReactNode } from "react";
import Markdown from "react-markdown";
import remarkGfm from "remark-gfm";
import { useI18n } from "../../i18n";
function CodeBlock({ children }: { children?: ReactNode }) {
  const { t } = useI18n();
  const [copied, setCopied] = useState(false);
  const code = children as ReactElement<{ className?: string; children?: string }>;
  const language = /language-(\S+)/.exec(code?.props?.className ?? "")?.[1] ?? "";
  const text = String(code?.props?.children ?? "").replace(/\n$/, "");
  return <div className="code-block"><div className="code-block-head"><span>{language}</span>
    <button type="button" className="code-block-copy" onClick={() => void navigator.clipboard.writeText(text).then(() => setCopied(true), () => setCopied(false))}>{copied ? t.work.copied : t.work.copy}</button>
  </div><pre className="mono"><code>{language === "diff" ? text.split("\n").map((line, index) => <span key={index} className={line.startsWith("+") ? "code-line-added" : line.startsWith("-") ? "code-line-removed" : undefined}>{line}{"\n"}</span>) : text}</code></pre></div>;
}
export function Message({ type, text, attachments }: { type: "user" | "assistant"; text: string; attachments?: string[] }) {
  if (type === "user") return <div className="message-user" data-testid="message-user">{text}{attachments?.length ? <div className="meta">{attachments.join(", ")}</div> : null}</div>;
  return <div className="prose" data-testid="message-assistant"><Markdown remarkPlugins={[remarkGfm]} skipHtml disallowedElements={["img"]}
    urlTransform={(url) => /^(https?:|mailto:)/i.test(url) ? url : ""}
    components={{ pre: CodeBlock, a: ({ href, children }) => href ? <a href={href} rel="noreferrer" target="_blank">{children}</a> : <span>{children}</span> }}>{text}</Markdown></div>;
}
