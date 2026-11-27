import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { useI18n } from "../../i18n";
import { Icon } from "../../ui/Icon";
import { IconButton } from "../../ui/primitives";
import { AttachmentPicker, type Attachment } from "./AttachmentPicker";
import { CommandList } from "./CommandList";
import type { Command } from "./sessionState";

export function Composer({ sessionId, model, working, disabled, target, onTarget, permission, initialFile, commands = [], onSend, onStop, children }: {
  sessionId?: string; model?: boolean; working?: boolean; disabled?: boolean; target: string; onTarget?: () => void; permission?: ReactNode;
  initialFile?: File | null; commands?: Command[]; onSend: (text: string, attachments: Attachment[]) => Promise<void>; onStop?: () => void; children?: ReactNode;
}) {
  const { t } = useI18n();
  const [input, setInput] = useState("");
  const [attachments, setAttachments] = useState<Attachment[]>([]);
  const [blocked, setBlocked] = useState(false);
  const [showAttachments, setShowAttachments] = useState(false);
  const [pickerKey, setPickerKey] = useState(0);
  const [sending, setSending] = useState(false);
  const textarea = useRef<HTMLTextAreaElement>(null);
  useEffect(() => { setAttachments([]); setBlocked(false); setPickerKey((key) => key + 1); }, [model]);
  const onAttachments = useCallback((ready: Attachment[], blocked: boolean) => { setAttachments(ready); setBlocked(blocked); }, []);
  useEffect(() => {
    if (textarea.current) { textarea.current.style.height = "auto"; textarea.current.style.height = `${textarea.current.scrollHeight}px`; }
  }, [input]);
  return <div className="work-composer"><form className="composer" onSubmit={(event) => {
    event.preventDefault();
    if (!input.trim() || blocked || sending || working || disabled) return;
    setSending(true);
    void onSend(input.trim(), attachments).then(() => { setInput(""); setAttachments([]); setBlocked(false); setPickerKey((key) => key + 1); }, () => undefined).finally(() => setSending(false));
  }}>
    {children}<CommandList commands={commands} input={input} onPick={(name) => setInput(`/${name} `)} />
    <textarea ref={textarea} className="composer-input" rows={1} aria-label={t.chat.message} placeholder={sessionId || model ? t.work.placeholderNext : t.work.placeholder} value={input} onChange={(event) => setInput(event.target.value)} />
    {!model && <AttachmentPicker key={pickerKey} sessionId={sessionId} expanded={showAttachments} initialFile={initialFile} onChange={onAttachments} />}
    <div className="composer-controls">
      {!model && <IconButton icon="plus" label={t.work.attach} aria-expanded={showAttachments} onClick={() => setShowAttachments(!showAttachments)} />}
      {permission}
      <button type="button" className="composer-target" title={target} onClick={onTarget} disabled={!onTarget || sending}><span>{target}</span>{onTarget && <Icon name="chevronDown" size={16} />}</button>
      {working && onStop ? <button type="button" className="composer-send" aria-label={t.chat.stop} onClick={onStop}><Icon name="stop" /></button> : <button type="submit" className="composer-send" aria-label={t.chat.send} disabled={!input.trim() || blocked || sending || disabled}><Icon name="send" /></button>}
    </div>
  </form></div>;
}
