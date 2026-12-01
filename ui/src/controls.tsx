import type { ComponentProps, InputHTMLAttributes, ReactElement, ReactNode, TextareaHTMLAttributes } from "react";
import { Alert, Select, TextArea, TextInput } from "@gravity-ui/uikit";
import { columns, labels, type Column } from "./model";

type BoardInputProps = Omit<InputHTMLAttributes<HTMLInputElement>, "size" | "type" | "value" | "defaultValue"> &
  Pick<ComponentProps<typeof TextInput>, "type" | "hasClear" | "startContent" | "value" | "defaultValue" | "size">;

export function BoardInput({ id, className, type, value, defaultValue, disabled, autoFocus, placeholder, name, tabIndex, readOnly, autoComplete, onChange,
  onBlur, onFocus, onKeyDown, onKeyUp,
  size, startContent, hasClear, "aria-invalid": invalid, ...controlProps }: BoardInputProps) {
  return <TextInput id={id} className={className} type={type} value={value} defaultValue={defaultValue}
    disabled={disabled} autoFocus={autoFocus} placeholder={placeholder} onChange={onChange}
    name={name} tabIndex={tabIndex} readOnly={readOnly} autoComplete={autoComplete}
    onBlur={onBlur} onFocus={onFocus} onKeyDown={onKeyDown} onKeyUp={onKeyUp}
    size={size} startContent={startContent} hasClear={hasClear} validationState={invalid ? "invalid" : undefined}
    controlProps={controlProps} />;
}

type BoardTextAreaProps = Omit<TextareaHTMLAttributes<HTMLTextAreaElement>, "value" | "defaultValue"> &
  Pick<ComponentProps<typeof TextArea>, "view" | "minRows" | "maxRows" | "value" | "defaultValue">;

export function BoardTextArea({ id, className, value, defaultValue, rows, minRows, maxRows, view,
  disabled, autoFocus, placeholder, name, tabIndex, readOnly, autoComplete, onChange,
  onBlur, onFocus, onKeyDown, onKeyUp, ...controlProps }: BoardTextAreaProps) {
  return <TextArea id={id} className={className} value={value} defaultValue={defaultValue} rows={rows}
    minRows={minRows} maxRows={maxRows} view={view} disabled={disabled} autoFocus={autoFocus}
    placeholder={placeholder} name={name} tabIndex={tabIndex} readOnly={readOnly} autoComplete={autoComplete}
    onChange={onChange} onBlur={onBlur} onFocus={onFocus} onKeyDown={onKeyDown} onKeyUp={onKeyUp} controlProps={controlProps} />;
}

type BoardSelectProps<T extends string> = {
  value: T;
  options: readonly { value: T; label: string; icon?: string }[];
  onChange: (value: T) => void;
  label?: string;
  "aria-label"?: string;
  "aria-describedby"?: string;
  id?: string;
  className?: string;
  disabled?: boolean;
  form?: string;
  placeholder?: string;
  title?: string;
  filterable?: boolean;
  onOpenChange?: (open: boolean) => void;
  view?: "normal" | "clear";
  size?: "s" | "m";
  align?: "start" | "end";
  selectedText?: ReactNode;
  renderValue?: (value: T) => ReactElement;
};

export function BoardSelect<T extends string>({
  value, options, onChange, label, "aria-label": ariaLabel, align, size = "s", selectedText, renderValue, ...props
}: BoardSelectProps<T>) {
  const selected = selectedText ?? renderValue?.(value);
  return <Select<unknown, T> {...props} size={size} aria-label={ariaLabel ?? label}
    value={options.some(option => option.value === value) ? [value] : []}
    options={options.map(option => ({ value: option.value, content: option.icon ? `${option.icon} ${option.label}` : option.label }))}
    renderOption={renderValue && (option => renderValue(option.value))}
    renderSelectedOptions={selected != null ? () => selected : undefined}
    popupPlacement={align === "end" ? ["bottom-end", "top-end"] : undefined}
    popupClassName="board-select-popup"
    onUpdate={([next]) => { if (next !== undefined && next !== value) onChange(next); }} />;
}

const statusOptions = columns.map(value => ({ value, label: labels[value] }));
function statusLabel(value: Column) {
  return <span className={`status-option ${value}`}><span className="column-dot" aria-hidden="true" />{labels[value]}</span>;
}

export function StatusSelect(props: Omit<BoardSelectProps<Column>, "options" | "selectedText" | "renderValue">) {
  return <BoardSelect {...props} options={statusOptions} renderValue={statusLabel} />;
}

export function Feedback({ role = "alert", theme = role === "alert" ? "danger" : "info", title, actions, className, children }: {
  role?: "alert" | "status";
  theme?: "danger" | "info" | "warning";
  title?: string;
  actions?: ReactNode;
  className?: string;
  children: ReactNode;
}) {
  return <div role={role} className={className}>
    <Alert size="s" theme={theme} title={title} message={children}
      actions={actions && <Alert.Actions>{actions}</Alert.Actions>} />
  </div>;
}
