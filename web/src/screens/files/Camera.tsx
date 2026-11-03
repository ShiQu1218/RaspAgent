import type { ChangeEvent } from "react";
import { useI18n } from "../../i18n";

interface Props {
  className: string;
  disabled?: boolean;
  onPhoto: (file: File) => void;
}

export function CameraInput({ className, disabled, onPhoto }: Props) {
  const { t } = useI18n();
  const onChange = (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0];
    event.target.value = "";
    if (file) onPhoto(file);
  };
  return (
    <label className={disabled ? `${className} is-disabled` : className}>
      {t.files.takePhoto}
      <input type="file" className="sr-only" accept="image/*" capture="environment" disabled={disabled} onChange={onChange} />
    </label>
  );
}
