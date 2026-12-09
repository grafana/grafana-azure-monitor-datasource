export function mockBoundingClientRect(rect: Partial<DOMRect> = {}): void {
  const defaults = { width: 400, height: 400, top: 0, left: 0, bottom: 400, right: 400, x: 0, y: 0 };
  const merged = { ...defaults, ...rect };

  Object.defineProperty(Element.prototype, 'getBoundingClientRect', {
    value: () => merged,
    configurable: true,
  });

  Object.defineProperty(HTMLElement.prototype, 'offsetWidth', {
    get: () => merged.width,
    configurable: true,
  });

  Object.defineProperty(HTMLElement.prototype, 'offsetHeight', {
    get: () => merged.height,
    configurable: true,
  });

  // @tanstack/virtual-core 3.19+ (used by the Combobox list) sizes the scroll element from
  // clientWidth/clientHeight instead of offsetWidth/offsetHeight.
  Object.defineProperty(Element.prototype, 'clientWidth', {
    get: () => merged.width,
    configurable: true,
  });

  Object.defineProperty(Element.prototype, 'clientHeight', {
    get: () => merged.height,
    configurable: true,
  });
}

export function mockComboboxRect() {
  mockBoundingClientRect({ width: 120, height: 120 });
}
