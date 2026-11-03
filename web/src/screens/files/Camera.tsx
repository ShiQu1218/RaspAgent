import { Icon } from "../../ui/Icon";
import { Button } from "../../ui/primitives";
import { useRef, type ChangeEvent } from "react";
import { useI18n } from "../../i18n";

interface Props {
  className: string;
  disabled?: boolean;
  onPhoto: (file: File) => void;
}

export function CameraInput({ className, disabled, onPhoto }: Props) {
  const { t } = useI18n();
  const input = useRef<HTMLInputElement>(null);
  const onChange = (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0];
    event.target.value = "";
    if (file) onPhoto(file);
  };
  return (
    <>
      <Button className={className} disabled={disabled} onClick={() => input.current?.click()}><Icon name="camera" />{t.files.takePhoto}</Button>
      <input ref={input} aria-label={t.files.takePhoto} type="file" hidden accept="image/*" capture="environment" disabled={disabled} onChange={onChange} />
    </>
  );
}
