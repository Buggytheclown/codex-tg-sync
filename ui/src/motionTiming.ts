// CSS transitions and WAAPI share the board's millisecond duration scale.
export function motionTiming(element: Element, speed: "fast" | "standard" | "expand", curve: "standard" | "expand") {
  const style = getComputedStyle(element);
  return {
    duration: Number.parseFloat(style.getPropertyValue(`--motion-${speed}`)) || 0,
    easing: style.getPropertyValue(`--ease-${curve}`).trim() || "linear",
  };
}
