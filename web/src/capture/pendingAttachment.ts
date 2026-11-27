let pending: File | null = null;

export function setPendingAttachment(file: File): void {
  pending = file;
}

export function peekPendingAttachment(): File | null {
  return pending;
}

export function clearPendingAttachment(file?: File | null): void {
  if (!file || pending === file) {
    pending = null;
  }
}

export function takePendingAttachment(): File | null {
  const file = pending;
  pending = null;
  return file;
}
