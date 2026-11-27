import { apiUrl } from "../../api/client";
import { useEffect, useRef, useState, type ChangeEvent } from "react";
import type { components } from "../../api/schema";
import { fill, useI18n } from "../../i18n";
import { Icon } from "../../ui/Icon";
import { Button } from "../../ui/primitives";
import { photoName } from "../files/transfer";

export type Attachment = components["schemas"]["Attachment"] & { file?: File };

interface Item {
  key: number;
  file: File;
  name: string;
  preview?: string;
  state: "sending" | "ready" | "failed";
  attachment?: Attachment;
}

interface Props {
  sessionId?: string;
  expanded?: boolean;
  initialFile?: File | null;
  /** Sending must wait while `blocked`, so a message never leaves without what it promised. */
  onChange: (attachments: Attachment[], blocked: boolean) => void;
}

export async function uploadAttachment(sessionId: string, name: string, file: File): Promise<Attachment> {
  const query = new URLSearchParams({ name });
  const response = await fetch(apiUrl(`/sessions/${encodeURIComponent(sessionId)}/attachments?${query}`), {
    method: "POST",
    headers: { "Content-Type": "application/octet-stream" },
    body: file,
  });
  if (!response.ok) throw new Error(`http_${response.status}`);
  return (await response.json()) as Attachment;
}

export function AttachmentPicker({ sessionId, expanded, initialFile, onChange }: Props) {
  const { t } = useI18n();
  const s = t.session;
  const [items, setItems] = useState<Item[]>([]);
  const nextKey = useRef(1);
  const previews = useRef(new Set<string>());
  const appliedInitial = useRef<File | null>(null);

  useEffect(() => {
    const ready = items.flatMap((item) => (item.attachment ? [item.attachment] : []));
    onChange(ready, items.some((item) => item.state !== "ready"));
  }, [items, onChange]);

  useEffect(() => {
    const urls = previews.current;
    return () => urls.forEach((url) => URL.revokeObjectURL(url));
  }, []);

  const update = (key: number, patch: Partial<Item>) =>
    setItems((current) => current.map((item) => (item.key === key ? { ...item, ...patch } : item)));

  const send = async (key: number, name: string, file: File) => {
    update(key, { state: "sending" });
    try {
      update(key, { state: "ready", attachment: sessionId ? await uploadAttachment(sessionId, name, file) : { name, path: "", isImage: file.type.startsWith("image/"), file } });
    } catch {
      update(key, { state: "failed" });
    }
  };

  const add = (file: File, name: string) => {
    const key = nextKey.current++;
    const preview = file.type.startsWith("image/") ? URL.createObjectURL(file) : undefined;
    if (preview) previews.current.add(preview);
    setItems((current) => [...current, { key, file, name, preview, state: "sending" }]);
    void send(key, name, file);
  };

  useEffect(() => {
    if (initialFile && appliedInitial.current !== initialFile) {
      appliedInitial.current = initialFile;
      add(initialFile, initialFile.name);
    }
  }, [initialFile]);

  const onFile = (event: ChangeEvent<HTMLInputElement>) => {
    const files = [...(event.target.files ?? [])];
    event.target.value = "";
    files.forEach((file) => add(file, file.name));
  };

  const remove = (item: Item) => {
    if (item.preview) {
      URL.revokeObjectURL(item.preview);
      previews.current.delete(item.preview);
    }
    setItems((current) => current.filter((candidate) => candidate.key !== item.key));
  };

  return (
    <div className="work-attachments">
      {items.map((item) => (
        <div key={item.key} className="work-attachments" data-testid="attachment">
          {item.preview && <img src={item.preview} alt="" />}
          <span className="meta">{item.name}</span>
          {item.state === "sending" && <span className="meta">{s.attaching}</span>}
          {item.state === "failed" && (
            <>
              <span role="alert" className="meta">
                {fill(s.attachFailed, { name: item.name })}
              </span>
              <button type="button" className="btn btn-ghost" onClick={() => void send(item.key, item.name, item.file)}>
                {t.files.retry}
              </button>
            </>
          )}
          <button type="button" className="btn btn-ghost" aria-label={fill(s.attachRemove, { name: item.name })} onClick={() => remove(item)}>
            {t.engines.remove}
          </button>
        </div>
      ))}
      {expanded && <div className="work-actions">
        <label className="btn">
          <Icon name="file" />{s.attachFile}
          <input type="file" className="sr-only" multiple onChange={onFile} />
        </label>
        <CameraInput className="btn" onPhoto={(file) => add(file, photoName(file))} />
      </div>}
    </div>
  );
}

function CameraInput({ className, onPhoto }: { className: string; onPhoto: (file: File) => void }) {
  const { t } = useI18n();
  const input = useRef<HTMLInputElement>(null);
  return <><Button className={className} onClick={() => input.current?.click()}><Icon name="camera" />{t.files.takePhoto}</Button><input ref={input} aria-label={t.files.takePhoto} type="file" hidden accept="image/*" capture="environment" onChange={(event) => { const file = event.target.files?.[0]; event.target.value = ""; if (file) onPhoto(file); }} /></>;
}
