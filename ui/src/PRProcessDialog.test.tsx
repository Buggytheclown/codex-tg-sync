// @vitest-environment jsdom
import { cleanup, fireEvent, screen, waitFor } from "@testing-library/react";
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
  render(<PRProcessDialog pr="42" onClose={vi.fn()} onOpenTask={opened} />);
  fireEvent.click(await screen.findByRole("button",{name:"Explain"}));
  await screen.findByText("Lost response");
  fireEvent.click(screen.getByRole("button",{name:"Explain"}));
  const again = await screen.findByRole("button",{name:"Start another run"});
  expect(commands[0]).toEqual(commands[1]);expect(opened).not.toHaveBeenCalled();
  fireEvent.click(again);
  await waitFor(()=>expect(opened).toHaveBeenCalledWith("new"));
  expect(commands[2].previous).toBe("prior");expect(commands[2].intent).not.toBe(commands[0].intent);
});
it("creates a custom process from the empty menu", async () => {
  const saved: PRProcess[] = [];
  vi.stubGlobal("fetch",vi.fn(async (_url:string, options: RequestInit)=>{
    if(options.method==="POST"){saved.push(JSON.parse(options.body as string));return Response.json(saved[0]);}
    return Response.json({processes:saved,review_prompt:"Review {{pr_url}} thoroughly"});
  }));
  render(<PRProcessDialog pr="42" onClose={vi.fn()} onOpenTask={vi.fn()} />);
  fireEvent.click(await screen.findByRole("button",{name:"Configure processes"}));
  expect(screen.queryByRole("button",{name:"Use PR review template"})).toBeNull();
  fireEvent.click(screen.getByRole("button",{name:"Add process"}));
  fireEvent.change(screen.getByLabelText("Menu name"),{target:{value:"My review"}});
  const prompt=screen.getByLabelText("First prompt") as HTMLTextAreaElement;
  expect(prompt.value).toBe("");
  fireEvent.change(prompt,{target:{value:"Only summarize {{pr_url}}"}});
  fireEvent.click(screen.getByRole("button",{name:"Save"}));
  await screen.findByRole("button",{name:"My review"});
  expect(saved[0]).toMatchObject({kind:"custom",chat_name:"{{pr_title}}",prompt:"Only summarize {{pr_url}}"});
});
