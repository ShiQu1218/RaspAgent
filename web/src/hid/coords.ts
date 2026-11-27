export interface RectLike {
  left: number;
  top: number;
  width: number;
  height: number;
}

export interface Point {
  x: number;
  y: number;
}

/**
 * Maps a viewport pointer event to normalized [0, 1] coordinates within an
 * object-fit: contain image, returning null if the tap landed in a letterbox.
 */
export function mapImagePoint(
  rect: RectLike,
  naturalWidth: number,
  naturalHeight: number,
  clientX: number,
  clientY: number,
): Point | null {
  if (rect.width <= 0 || rect.height <= 0 || naturalWidth <= 0 || naturalHeight <= 0) {
    return null;
  }
  const boxAspect = rect.width / rect.height;
  const imgAspect = naturalWidth / naturalHeight;
  let renderW: number;
  let renderH: number;
  let offsetX: number;
  let offsetY: number;
  if (imgAspect > boxAspect) {
    renderW = rect.width;
    renderH = rect.width / imgAspect;
    offsetX = 0;
    offsetY = (rect.height - renderH) / 2;
  } else {
    renderH = rect.height;
    renderW = rect.height * imgAspect;
    offsetX = (rect.width - renderW) / 2;
    offsetY = 0;
  }
  const relX = clientX - rect.left - offsetX;
  const relY = clientY - rect.top - offsetY;
  if (relX < 0 || relX > renderW || relY < 0 || relY > renderH) {
    return null;
  }
  return {
    x: Math.min(1, Math.max(0, relX / renderW)),
    y: Math.min(1, Math.max(0, relY / renderH)),
  };
}
