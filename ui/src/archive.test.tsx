// @vitest-environment jsdom
import {act,cleanup,fireEvent,screen,waitFor,within} from "@testing-library/react";
import {render} from "./testRender";
import {afterEach,expect,it,vi} from "vitest";
import {App} from "./App";
import type { DoneArchiveItem } from "./DoneArchive";
import {PRDoneDialog} from "./PRDoneDialog";
import {compactTask,emptyConfig,type Task} from "./model";
afterEach(()=>{cleanup();vi.unstubAllGlobals();vi.useRealTimers();window.localStorage.clear();window.history.replaceState(null,"","/")});
const stubStream = () => vi.stubGlobal("EventSource", class { onopen = null; onerror = null; addEventListener() {} close() {} });
const task=(id:string,column:Task["column"]):Task=>({id,title:id,column,description:"",position:0,thread_id:"",source_url:"",source_key:"",config:emptyConfig(),version:1,created_at:"",updated_at:"",requests:[]});

it("requires confirmation of the updated Done preview after a version conflict", async () => {
  let version = 1;
  const submitted: { id: string; version: number }[][] = [];
  const onConflict = vi.fn();
  const onMoved = vi.fn();
  const onClose = vi.fn();
  const archived = compactTask({ ...task("review", "done"), version: 3 });
  vi.stubGlobal("fetch", vi.fn(async (_path: string, init?: RequestInit) => {
    if (init?.method !== "POST") {
      return { ok: true, status: 200, json: async () => [
        { id: "review", version, title: version === 1 ? "Original title" : "Changed title", column: "todo" },
      ] };
    }
    submitted.push(JSON.parse(String(init.body)).cards);
    if (version === 1) {
      version = 2;
      return { ok: false, status: 409, json: async () => ({ error: "Card changed" }) };
    }
    return { ok: true, status: 200, json: async () => [archived] };
  }));
  render(<PRDoneDialog id="42" onClose={onClose} onMoved={onMoved} onConflict={onConflict} />);
  const dialog = within(await screen.findByRole("dialog", { name: "Move PR #42 cards to Done" }));
  await dialog.findByText("Original title");
  fireEvent.click(dialog.getByRole("button", { name: "Move to Done" }));
  await dialog.findByRole("alert");
  expect(dialog.getByText("Changed title")).toBeTruthy();
  expect(submitted).toEqual([[{ id: "review", version: 1 }]]);
  expect(onConflict).toHaveBeenCalledTimes(1);
  expect(onClose).not.toHaveBeenCalled();
  fireEvent.click(dialog.getByRole("button", { name: "Move to Done" }));
  await waitFor(() => expect(onMoved).toHaveBeenCalledWith([archived]));
  expect(submitted[1]).toEqual([{ id: "review", version: 2 }]);
});

it("loads the archive on demand, retains pages on error and ignores an obsolete search", async () => {
  stubStream();
  let finishOldSearch = () => {};
  let failMore = true;
  const row = (id: string) => ({ id, title: id, version: 1, done_at: "" });
  const archived = { ...task("older result", "done"), ticket_url: "https://st.yandex-team.ru/TEAM-42" };
  const active = task("active", "todo");
  const page = (items: DoneArchiveItem[], next_cursor?: string) => ({ items, next_cursor, has_archive: true });
  const reply = (data: unknown, status = 200) => ({ ok: status === 200, status, json: async () => data });
  const fetchMock = vi.fn(async (path: string) => {
    const url = new URL(path, "http://board");
    if (url.pathname === "/v1/done-archive") {
      if (url.searchParams.get("q") === "obsolete") {
        await new Promise<void>(resolve => { finishOldSearch = resolve; });
        return reply(page([row("obsolete result")]));
      }
      if (url.searchParams.has("cursor")) {
        if (failMore) { failMore = false; return reply({ error: "Unavailable" }, 503); }
        return reply(page([row("earlier row")]));
      }
      return reply(url.searchParams.get("q") === "TEAM-42"
        ? page([{ ...row(archived.id), ticket_url: archived.ticket_url }])
        : page([row("first row")], "more"));
    }
    return reply(path === "/v1/task-cards" ? [compactTask(active)]
      : path === `/v1/tasks/${archived.id}` ? archived : []);
  });
  vi.stubGlobal("fetch", fetchMock);
  window.localStorage.setItem("codex-tg.show-done", "true");
  render(<App />);
  await screen.findByRole("button", { name: /TASK active/ });
  const boardSearch = screen.getByRole("textbox", { name: "Search tasks" });
  fireEvent.change(boardSearch, { target: { value: "active" } });
  const requests = () => fetchMock.mock.calls.filter(([path]) => path.startsWith("/v1/done-archive")).length;
  expect(requests()).toBe(0);
  fireEvent.click(screen.getByRole("button", { name: /^Done$/ }));
  const archive = within(await screen.findByRole("main", { name: "Done archive" }));
  const first = await archive.findByRole("button", { name: "first row" });
  expect(screen.queryByRole("main", { name: "Task board" })).toBeNull();
  fireEvent.click(archive.getByRole("button", { name: "Load more" }));
  await archive.findByText("Unavailable");
  expect(archive.getByRole("button", { name: "first row" })).toBe(first);
  fireEvent.click(archive.getByRole("button", { name: "Retry archive" }));
  await archive.findByRole("button", { name: "earlier row" });
  expect(archive.getAllByRole("button", { name: "first row" })).toEqual([first]);
  const beforeFocus = requests();
  await act(async () => { fireEvent.focus(window); });
  expect(requests()).toBe(beforeFocus);

  const search = archive.getByRole("textbox", { name: "Search Done" });
  fireEvent.change(search, { target: { value: "obsolete" } });
  fireEvent.change(search, { target: { value: "TEAM-42" } });
  const selectedRow = await archive.findByRole("button", { name: /older result.*TEAM-42/ });
  await act(async () => finishOldSearch());
  expect(archive.queryByText("obsolete result")).toBeNull();
  fireEvent.click(selectedRow);
  const inspector = within(screen.getByRole("complementary", { name: "Task details and settings" }));
  expect((await inspector.findByRole("link", { name: /TEAM-42/ })).getAttribute("href")).toBe(archived.ticket_url);
  fireEvent.click(inspector.getByRole("button", { name: "Close details" }));
  expect(document.activeElement).toBe(selectedRow);
  expect((search as HTMLInputElement).value).toBe("TEAM-42");
  fireEvent.click(screen.getByRole("button", { name: "Back to board" }));
  expect((screen.getByRole("textbox", { name: "Search tasks" }) as HTMLInputElement).value).toBe("active");
  expect(fetchMock.mock.calls.every(([path]) => !path.includes("done=true") && !path.includes("column=done"))).toBe(true);
});

it("opens a Done deep link without loading the archive",async()=>{
 const archived=task("archived","done");window.localStorage.clear();window.history.replaceState(null,"","/?task=archived");
 vi.stubGlobal("EventSource",class{onopen=null;onerror=null;addEventListener(){}close(){}});
 const fetchMock=vi.fn(async(path:string)=>({ok:true,status:200,json:async()=>path==="/v1/tasks/archived"?archived:[]}));vi.stubGlobal("fetch",fetchMock);
 render(<App/>);expect((await screen.findByLabelText("Title") as HTMLInputElement).value).toBe("archived");
 expect(fetchMock.mock.calls.some(([path])=>path.startsWith("/v1/done-archive"))).toBe(false);
 fireEvent.focus(window);await act(async()=>{});
 expect(fetchMock.mock.calls.filter(([path])=>path==="/v1/tasks/archived")).toHaveLength(1);
});
it("offers retry when a Done deep link detail fails before a card is loaded",async()=>{
 window.localStorage.clear();window.history.replaceState(null,"","/?task=archived");
 vi.stubGlobal("EventSource",class{onopen=null;onerror=null;addEventListener(){}close(){}});
 let failed=true;const archived=task("archived","done");
 vi.stubGlobal("fetch",vi.fn(async(path:string)=>({ok:path!=="/v1/tasks/archived"||!failed,status:failed&&path==="/v1/tasks/archived"?503:200,json:async()=>path==="/v1/tasks/archived"?(failed?{error:"Unavailable"}:archived):[]})));
 render(<App/>);await screen.findByText("Unavailable");failed=false;
 fireEvent.click(screen.getByRole("button",{name:"Retry details"}));
 expect((await screen.findByLabelText("Title") as HTMLInputElement).value).toBe("archived");
});
it("keeps newer Done rows and removes a confirmed reopen even after a late archive response", async () => {
  stubStream();
  let current = { ...task("fixture", "done"), version: 4 };
  let active = [{ ...task("fixture", "todo"), version: 3 }];
  let finishMore = () => {};
  let finishMove: (() => void) | undefined;
  vi.stubGlobal("fetch", vi.fn(async (path: string, init?: RequestInit) => {
    const url = new URL(path, "http://board");
    let payload: unknown = [];
    if (url.pathname === "/v1/done-archive") {
      const stale = { id: current.id, title: current.title, version: 4 };
      if (url.searchParams.has("cursor")) {
        await new Promise<void>(resolve => { finishMore = resolve; });
        payload = { items: [stale, { id: "other", title: "Other", version: 1 }], has_archive: true };
      } else {
        payload = { items: [stale], next_cursor: "more", has_archive: true };
      }
    } else if (path.endsWith("/move")) {
      expect(JSON.parse(String(init?.body)).expected_version).toBe(4);
      await new Promise<void>(resolve => { finishMove = resolve; });
      current = { ...current, column: "todo", version: 5 };
      active = [current];
      payload = current;
    } else if (path === "/v1/task-cards") payload = active.map(item => compactTask(item));
    else if (path === "/v1/tasks/fixture") payload = current;
    return { ok: true, status: 200, json: async () => payload };
  }));
  render(<App />);
  await screen.findByRole("button", { name: /TASK fixture/ });
  fireEvent.click(screen.getByRole("button", { name: /^Done$/ }));
  const archive = within(screen.getByRole("main", { name: "Done archive" }));
  fireEvent.click(await archive.findByRole("button", { name: "fixture" }));
  await screen.findByLabelText("Title");
  fireEvent.click(archive.getByRole("button", { name: "Load more" }));
  fireEvent.click(screen.getByRole("combobox", { name: "Move task" }));
  fireEvent.click(await screen.findByRole("option", { name: /Todo/i }));
  expect(archive.getByRole("button", { name: "fixture" })).toBeTruthy();
  await waitFor(() => expect(finishMove).toBeDefined());
  await act(async () => finishMove!());
  await act(async () => finishMore());
  await archive.findByRole("button", { name: "Other" });
  expect(archive.queryByRole("button", { name: "fixture" })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Back to board" }));
  expect(screen.getByRole("button", { name: /TASK fixture/ })).toBeTruthy();
});

it("reloads the version after a Done move conflict and allows retry in the archive", async () => {
  stubStream();
  let current = task("blocked", "done");
  const versions: number[] = [];
  const fetchMock = vi.fn(async (path: string, init?: RequestInit) => {
    let status = 200;
    let payload: unknown = [];
    if (path.startsWith("/v1/done-archive")) {
      payload = { items: [{ id: current.id, title: current.title, version: current.version }], has_archive: true };
    } else if (path.endsWith("/move")) {
      const { expected_version } = JSON.parse(String(init?.body));
      versions.push(expected_version);
      if (versions.length === 1) {
        current = { ...current, description: "Externally edited", version: 2 };
        status = 409;
        payload = { error: "Card changed" };
      } else {
        current = { ...current, column: "todo", version: 3 };
        payload = current;
      }
    } else if (path === "/v1/tasks/blocked") payload = current;
    else if (path === "/v1/task-cards" && current.column === "todo") payload = [compactTask(current)];
    return { ok: status === 200, status, json: async () => payload };
  });
  vi.stubGlobal("fetch", fetchMock);
  render(<App />);
  fireEvent.click(screen.getByRole("button", { name: /^Done$/ }));
  const archive = within(screen.getByRole("main", { name: "Done archive" }));
  const search = archive.getByRole("textbox", { name: "Search Done" }) as HTMLInputElement;
  fireEvent.change(search, { target: { value: "blocked" } });
  fireEvent.click(await archive.findByRole("button", { name: "blocked" }));
  const reopen = async () => {
    fireEvent.click(await screen.findByRole("combobox", { name: "Move task" }));
    fireEvent.click(await screen.findByRole("option", { name: /^Todo$/i }));
  };
  await reopen();
  await archive.findByText(/retry your move/i);
  await screen.findByRole("button", { name: "Reload latest overview" });
  expect(search.value).toBe("blocked");
  expect(archive.getByRole("button", { name: "blocked" })).toBeTruthy();
  await reopen();
  await waitFor(() => expect(archive.queryByRole("button", { name: "blocked" })).toBeNull());
  expect(versions).toEqual([1, 2]);
});

it("reloads a conflicting Done detail explicitly while preserving the edit draft",async()=>{
 window.localStorage.clear();window.history.replaceState(null,"","/?task=archived");let current=task("archived","done");let patches=0;
 vi.stubGlobal("EventSource",class{onopen=null;onerror=null;addEventListener(){}close(){}});
 const fetchMock=vi.fn(async(path:string,init?:RequestInit)=>{
  if(init?.method==="PATCH"){patches++;return {ok:false,status:409,json:async()=>({error:"Card changed"})}}
  return {ok:true,status:200,json:async()=>path==="/v1/tasks/archived"?current:[]};
 });vi.stubGlobal("fetch",fetchMock);
 render(<App/>);const title=await screen.findByLabelText("Title");
 current={...current,title:"External title",version:2};
 fireEvent.change(title,{target:{value:"My draft"}});fireEvent.blur(title);
 await waitFor(()=>expect(patches).toBe(1));await act(async()=>{});
 expect(fetchMock.mock.calls.filter(([path,init])=>path==="/v1/tasks/archived"&&(!init?.method||init.method==="GET"))).toHaveLength(1);
 fireEvent.click(screen.getByRole("button",{name:"Reload details"}));
 await screen.findByRole("button",{name:"Reload latest overview"});
 expect((screen.getByLabelText("Title") as HTMLInputElement).value).toBe("My draft");
 expect(fetchMock.mock.calls.filter(([path,init])=>path==="/v1/tasks/archived"&&(!init?.method||init.method==="GET"))).toHaveLength(2);
});
