import { screen, within } from "storybook/test";
import type { Meta, StoryObj } from "@storybook/react-vite";
import { CardSample } from "./storybook/CardSample";
import { exampleCard, exampleTask } from "./storybook/boardFixture";

const meta = {
  title: "Rows/Connections",
  tags: ["autodocs"],
} satisfies Meta;
export default meta;
type Story = StoryObj<typeof meta>;

const linked = exampleCard(exampleTask({ thread_id: "storybook-example-thread", ticket_url: "https://st.yandex-team.ru/DEMO-42" }));

export const LinkedAndEmpty: Story = {
  render: () => <><CardSample initial={linked} /><CardSample initial={exampleCard(exampleTask())} /></>,
};

export const EditErrors: Story = {
  render: () => <CardSample initial={linked} failOnce />,
  play: async ({ canvas, userEvent }) => {
    canvas.getByRole("button", { name: "Edit ticket" }).focus({ preventScroll: true });
    await userEvent.keyboard("{Enter}");
    const dialog = within(await screen.findByRole("dialog"));
    const field = dialog.getByRole("textbox", { name: "Ticket key or URL" });
    await userEvent.clear(field);
    await userEvent.type(field, "DEMO-78");
    await userEvent.click(dialog.getByRole("button", { name: "Save ticket" }));
    await dialog.findByRole("alert");
  },
};
