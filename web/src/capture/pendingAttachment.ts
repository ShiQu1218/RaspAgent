let pending: File | null = null;

export function setPendingAttachment(file: File): void {
  pending = file;
}

export function takePendingAttachment(): File | null {
  const file = pending;
  pending = null;
  return file;
}
