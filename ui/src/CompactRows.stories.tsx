import { useState } from "react";
import type { Meta, StoryObj } from "@storybook/react-vite";
import { compactTask } from "./model";
import type { Task } from "./model";
import { CompactRow } from "./storybook/CompactRow";
import { examplePR, exampleSchedule, exampleTask, exampleWaiting } from "./storybook/boardFixture";

const variants = {
  register: "Реестр",
  cards: "Отдельные строки",
  inline: "Метки у названия",
  split: "Ссылки справа",
  baseline: "Подстрочник",
};
const roundTwo = {
  register: "Реестр",
  plain: "Без разделителей",
  cards: "Отдельные строки",
  pair: "Статус и поллинг в паре",
  quiet: "Пустая ячейка",
};
type NextVariant = keyof typeof roundTwo;
type Variant = keyof typeof variants;
const samples = [
  exampleTask({ title: "Проверить повторную отправку после восстановления соединения", priority: "high",
    ticket_url: "https://st.yandex-team.ru/DEMO-42", thread_id: "storybook-task" }),
  exampleTask({ title: "Дождаться ответа ревьюера", column: "polling", polling: exampleWaiting(),
    ticket_url: "https://st.yandex-team.ru/DEMO-78", thread_id: "storybook-review" }),
  { ...exampleSchedule(), title: "Собрать утреннюю сводку", column: "polling" as const, priority: "low" as const },
  { ...examplePR(), title: "Разобрать изменения", column: "inbox" as const, polling: undefined },
];

function Row({ sample, selected, onSelect, next }: {
  sample: Task; selected: boolean; onSelect: () => void; next?: NextVariant;
}) {
  const [task, setTask] = useState(sample);
  const [scheduled] = useState(() => new Date(Date.now() + 12 * 60000).toISOString());
  const card = compactTask(task, task.polling?.type === "cron" ? [{ type: "cron", next_scheduled_at: scheduled }] : undefined);
  return <CompactRow sample={card} selected={selected} aligned={!!next} onSelect={onSelect}
    onPriority={priority => setTask(old => ({ ...old, priority }))} onStatus={column => setTask(old => ({ ...old, column }))}
    onTicket={async (ticket_url, version) => {
      const saved = { ...task, ticket_url, version: version + 1 };
      setTask(saved);
      return compactTask(saved);
    }} onChat={async (thread_id, version) => {
      const saved = { ...task, thread_id, version: version + 1 };
      setTask(saved);
      return saved;
    }} />;
}

function Rows({ variant, overview = false }: { variant: Variant; overview?: boolean }) {
  const [selected, setSelected] = useState(-1);
  const rows = overview ? samples.slice(0, 3) : samples;
  return <section className={`cr-section cr-${variant}`} aria-label={variants[variant]}>
    <h2>{variants[variant]}</h2>
    <div className="cr-list" role="list">{rows.map((task, i) =>
      <Row key={task.title} sample={task} selected={i === selected} onSelect={() => setSelected(i)} />)}
    </div>
  </section>;
}

const meta = { title: "Cards/Compact rows", parameters: { layout: "fullscreen" } } satisfies Meta;
export default meta;
type Story = StoryObj<typeof meta>;
function example(variant: Variant): Story {
  return { name: variants[variant], render: () => <div className="cr-gallery"><Rows variant={variant} /></div> };
}
export const Compare: Story = {
  name: "Сравнить пять вариантов",
  render: () => <div className="cr-gallery">{(Object.keys(variants) as Variant[]).map(variant =>
    <Rows key={variant} variant={variant} overview />)}</div>,
};
export const Register = example("register");
export const Cards = example("cards");
export const Inline = example("inline");
export const Split = example("split");
export const Baseline = example("baseline");

function NextRows({ variant }: { variant: NextVariant }) {
  const [selected, setSelected] = useState(-1);
  return <section className={`cr-section cr-next cr-next-${variant}`} aria-label={roundTwo[variant]}>
    <h2>{roundTwo[variant]}</h2>
    <div className="cr-list" role="list">{samples.map((task, i) =>
      <Row key={task.title} sample={task} next={variant} selected={i === selected} onSelect={() => setSelected(i)} />)}
    </div>
  </section>;
}

export const ChatFirst: Story = {
  name: "Второй раунд · чат слева",
  render: () => <div className="cr-gallery">{(Object.keys(roundTwo) as NextVariant[]).map(variant =>
    <NextRows key={variant} variant={variant} />)}</div>,
};

export const Aligned: Story = {
  name: "Выровненные строки",
  render: () => <div className="cr-gallery"><NextRows variant="quiet" /></div>,
};
