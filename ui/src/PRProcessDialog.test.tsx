// @vitest-environment jsdom
import { cleanup, fireEvent, screen, waitFor } from "@testing-library/react";
import { StrictMode } from "react";
import { afterEach, expect, it, vi } from "vitest";
import { PRProcessDialog, type PRProcess } from "./PRProcessDialog";
import { render } from "./testRender";

afterEach(() => { cleanup(); vi.unstubAllGlobals(); });
const explain: PRProcess = {id:"explain",version:1,name:"Explain",kind:"custom",chat_name:"Explain #{{pr_id}}",prompt:"Explain {{pr_url}}"};
it("only reruns explicitly and reuses an intent after a lost response", async () => {
  const opened = vi.fn().mockResolvedValue(undefined);
  const commands: {previous: string; intent: string}[] = [];
  vi.stubGlobal("fetch", vi.fn(async (_url: string, options: RequestInit) => {
    if (options.method === "GET") return Response.json({processes:[explain],review_prompt:"Review"});
    commands.push(JSON.parse(options.body as string));
    if (commands.length === 1) throw new Error("Lost response");
    return Response.json(commands.length === 2 ? {existing:true,task_id:"prior"} : {existing:false,task_id:"new"});
  }));
  render(<StrictMode><PRProcessDialog pr="42" action={{ kind: "run", process: explain }} onClose={vi.fn()} onOpenTask={opened} /></StrictMode>);
  await screen.findByText("Lost response");
  expect(commands).toHaveLength(1);
  fireEvent.click(screen.getByRole("button",{name:"Retry launch"}));
  const again = await screen.findByRole("button",{name:"Start another run"});
  expect(commands[0]).toEqual(commands[1]);expect(opened).not.toHaveBeenCalled();
  fireEvent.click(again);
  await waitFor(()=>expect(opened).toHaveBeenCalledWith("new"));
  expect(commands[2].previous).toBe("prior");expect(commands[2].intent).not.toBe(commands[0].intent);
});

it.each([404, 409])("returns to the PR to load a fresh process after %i", async status => {
  const close = vi.fn();
  const request = vi.fn(async () => Response.json({ error: "Process changed; reopen the menu" }, { status }));
  vi.stubGlobal("fetch", request);
  render(<PRProcessDialog pr="42" action={{ kind: "run", process: explain }} onClose={close} onOpenTask={vi.fn()} />);
  fireEvent.click(await screen.findByRole("button", { name: "Back to PR" }));
  expect(screen.queryByRole("button", { name: "Retry launch" })).toBeNull();
  expect(request).toHaveBeenCalledOnce();
  expect(close).toHaveBeenCalledOnce();
});
it("creates a custom process from the empty menu", async () => {
  const saved: PRProcess[] = [];
  vi.stubGlobal("fetch",vi.fn(async (_url:string, options: RequestInit)=>{
    if(options.method==="POST"){saved.push(JSON.parse(options.body as string));return Response.json(saved[0]);}
    return Response.json({processes:saved,review_prompt:"Review {{pr_url}} thoroughly"});
  }));
  render(<PRProcessDialog pr="42" action={{ kind: "configure", catalog: Promise.resolve({ processes: [] }) }} onClose={vi.fn()} onOpenTask={vi.fn()} />);
  expect(screen.queryByRole("button",{name:"Use PR review template"})).toBeNull();
  fireEvent.click(await screen.findByRole("button",{name:"Add process"}));
  fireEvent.change(screen.getByLabelText("Menu name"),{target:{value:"My review"}});
  const prompt=screen.getByLabelText("First prompt") as HTMLTextAreaElement;
  expect(prompt.value).toBe("");
  fireEvent.change(prompt,{target:{value:"Only summarize {{pr_url}}"}});
  fireEvent.click(screen.getByRole("button",{name:"Save"}));
  await screen.findByRole("button",{name:"My review"});
  expect(saved[0]).toMatchObject({kind:"custom",chat_name:"{{pr_title}}",prompt:"Only summarize {{pr_url}}"});
});

it.each([
  { field: "cwd", cleared: { cwd: "", model: "review-model", reasoning_effort: "high" } },
  { field: "model", cleared: { cwd: "/workspace/default", model: "", reasoning_effort: "high" } },
  { field: "reasoning_effort", cleared: { cwd: "/workspace/default", model: "review-model", reasoning_effort: "" } },
])("shows inherited settings and clears only the $field override", async ({ field, cleared }) => {
  const commands: PRProcess[] = [];
  const catalog = {
    processes: [explain],
    execution_defaults: {
      custom: { cwd: { value: "/workspace/default", source: "external_default" }, model: { value: "", source: "codex_default" }, reasoning_effort: { value: "medium", source: "review_source" } },
    },
  };
  vi.stubGlobal("fetch", vi.fn(async (_url: string, options: RequestInit) => {
    const saved = JSON.parse(String(options.body)) as PRProcess;
    commands.push(saved);
    return Response.json({ ...saved, version: saved.version + 1 });
  }));
  render(<PRProcessDialog pr="42" action={{ kind: "configure", catalog: Promise.resolve(catalog) }}
    onClose={vi.fn()} onOpenTask={vi.fn()} />);
  fireEvent.click(await screen.findByRole("button", { name: "Explain" }));
  const settings = () => screen.getByRole("button", { name: "Execution settings" });
  expect(settings().getAttribute("aria-expanded")).toBe("false");
  expect(screen.queryByRole("textbox", { name: "Working directory" })).toBeNull();
  fireEvent.click(settings());
  const cwd = () => screen.getByLabelText<HTMLInputElement>("Working directory");
  const model = () => screen.getByLabelText<HTMLInputElement>("Model");
  expect(cwd().value).toBe("");
  expect(screen.getByText(/External launch default.*workspace/)).toBeTruthy();
  expect(screen.getByText(/Codex default/)).toBeTruthy();
  expect(screen.getByText(/PR review source · medium/)).toBeTruthy();
  fireEvent.change(cwd(), { target: { value: "/workspace/default" } });
  fireEvent.change(model(), { target: { value: "review-model" } });
  const reasoning = () => screen.getByRole("combobox", { name: "Reasoning" });
  fireEvent.click(reasoning());
  fireEvent.click(await screen.findByRole("option", { name: "high" }));
  fireEvent.click(screen.getByRole("button", { name: "Save" }));
  fireEvent.click(await screen.findByRole("button", { name: "Explain" }));
  expect(settings().getAttribute("aria-expanded")).toBe("false");
  fireEvent.click(settings());
  expect(cwd().value).toBe("/workspace/default");
  expect(model().value).toBe("review-model");
  expect(reasoning().textContent).toContain("high");
  if (field === "reasoning_effort") {
    fireEvent.click(reasoning());
    fireEvent.click(await screen.findByRole("option", { name: "Default" }));
  } else {
    fireEvent.change(field === "cwd" ? cwd() : model(), { target: { value: "" } });
  }
  fireEvent.click(screen.getByRole("button", { name: "Save" }));
  await screen.findByRole("button", { name: "Explain" });
  expect(commands.map(p => p.execution_overrides)).toEqual([
    { cwd: "/workspace/default", model: "review-model", reasoning_effort: "high" },
    cleared,
  ]);
});

it("keeps a review draft after a save conflict when its inherited settings are unavailable", async () => {
  const review = { ...explain, kind: "review" as const, name: "Review" };
  const catalog = { processes: [review], execution_defaults: { review: { unavailable: true } } };
  vi.stubGlobal("fetch", vi.fn(async () => Response.json({ error: "Process changed" }, { status: 409 })));
  render(<PRProcessDialog pr="42" action={{ kind: "configure", catalog: Promise.resolve(catalog) }}
    onClose={vi.fn()} onOpenTask={vi.fn()} />);
  fireEvent.click(await screen.findByRole("button", { name: "Review" }));
  fireEvent.click(screen.getByRole("button", { name: "Execution settings" }));
  const cwd = screen.getByLabelText<HTMLInputElement>("Working directory");
  expect(screen.getByRole("status").textContent).toContain("Inherited settings unavailable");
  fireEvent.change(cwd, { target: { value: "/workspace/mine" } });
  fireEvent.click(screen.getByRole("button", { name: "Save" }));
  await screen.findByText("Process changed");
  expect(cwd.value).toBe("/workspace/mine");
  expect(screen.getByRole("button", { name: "Discard draft and refresh" })).toBeTruthy();
});
