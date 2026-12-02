import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, expect, it, vi } from "vitest";
import type { ReactNode } from "react";
import type { components } from "../../../api/schema";
import type * as APIClientModule from "../../lib/api-client";

const mocks = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), put: vi.fn(), openExternal: vi.fn() }));
vi.mock("../../lib/api-client", async (original) => ({
	...(await original<typeof APIClientModule>()),
	apiClient: { GET: mocks.get, POST: mocks.post, PUT: mocks.put },
}));
vi.mock("../../lib/bridge", () => ({ aoBridge: { app: { openExternal: mocks.openExternal } } }));

import { AIOAccountPanel, AIOSettingsSection } from "./AIOSettingsSection";

const main = { name: "main", label: "Main", email: "main@example.test", active: true, primary: true, needsLogin: false };
const work = { name: "work", label: "Work", email: "work@example.test", active: false, primary: false, needsLogin: false };
let accounts: components["schemas"]["AIOProfilesResponse"];
let installed: boolean;
let dashboardRunning: boolean;
let dashboardOwned: boolean;

beforeEach(() => {
	installed = true;
	dashboardRunning = true;
	dashboardOwned = false;
	accounts = { profiles: [main, work], keyringAvailable: true, unavailable: false };
	mocks.get.mockReset().mockImplementation(async (path: string) => {
		if (path.endsWith("/aio")) return { data: { supported: true, installed, dashboardRunning, dashboardOwned } };
		if (path.endsWith("/profiles")) return { data: accounts };
		throw new Error(`Unexpected request: ${path}`);
	});
	mocks.post.mockReset().mockResolvedValue({ response: { ok: true } });
	mocks.put.mockReset().mockImplementation(async (_path, { body }) => {
		dashboardRunning = dashboardOwned = body.running;
		return { data: { supported: true, installed, dashboardRunning, dashboardOwned } };
	});
	mocks.openExternal.mockReset().mockResolvedValue(undefined);
});

function show(body: ReactNode) {
	return render(<QueryClientProvider client={new QueryClient()}>{body}</QueryClientProvider>);
}

it("retries a rejected switch after AGY closes without requiring manual refresh", async () => {
	const onSwitched = vi.fn();
	mocks.post.mockResolvedValueOnce({ response: { ok: false }, error: { code: "AIO_AGY_RUNNING", message: "AGY is still open" } });
	mocks.post.mockImplementationOnce(async () => {
		accounts = { ...accounts, profiles: [{ ...main, active: false }, { ...work, active: true }], job: { action: "switch", state: "complete" } };
		return { response: { ok: true } };
	});
	show(<AIOAccountPanel nativeAuthBusy={false} onSwitched={onSwitched} />);
	const button = await screen.findByRole("button", { name: "Switch to Work" });
	expect(screen.getByText("main@example.test")).toBeInTheDocument();
	await userEvent.click(button);
	expect(await screen.findByRole("alert")).toHaveTextContent("Close open AGY sessions");
	expect(button).toBeEnabled();
	await userEvent.click(button);
	expect(mocks.post).toHaveBeenCalledWith("/api/v1/agents/agy/aio/profiles", { body: { action: "switch", name: "work" } });
	expect(await screen.findByRole("button", { name: "Switch to Main" })).toBeEnabled();
	await waitFor(() => expect(onSwitched).toHaveBeenCalledOnce());
});

it("shows incomplete browser sign-in", async () => {
	mocks.post.mockImplementationOnce(async () => {
		accounts = { ...accounts, job: { action: "login", state: "failed", reason: "oauth_setup" } };
		return { response: { ok: true } };
	});
	show(<AIOAccountPanel nativeAuthBusy={false} />);
	await userEvent.click(await screen.findByRole("button", { name: "Add AGY account" }));
	expect(await screen.findByRole("alert")).toHaveTextContent("requires OAuth client configuration");
});

it("opens the official Linux installation instructions when AIO is missing", async () => {
	installed = false;
	show(<AIOSettingsSection />);
	await screen.findByText(/Follow the Linux instructions/);
	await userEvent.click(screen.getByRole("button", { name: "Install AIO" }));
	expect(mocks.openExternal).toHaveBeenCalledWith("https://github.com/voidvenom/all-in-one#kurulum");
	expect(screen.getByText(/available only on Linux/)).toBeInTheDocument();
});

it("starts and stops an owned dashboard and pauses AGY account controls", async () => {
	dashboardRunning = false;
	show(<><AIOSettingsSection /><AIOAccountPanel nativeAuthBusy={false} /></>);
	await screen.findByText("AGY account management is paused");
	expect(mocks.get.mock.calls.some(([path]) => path.endsWith("/profiles"))).toBe(false);
	await userEvent.click(await screen.findByRole("button", { name: "Start dashboard" }));
	await screen.findByRole("button", { name: "Switch to Work" });
	await userEvent.click(await screen.findByRole("button", { name: "Stop dashboard" }));
	await screen.findByText("AGY account management is paused");
	expect(screen.queryByRole("button", { name: "Switch to Work" })).not.toBeInTheDocument();
});

it("does not offer to stop a dashboard launched outside Orchestrator", async () => {
	show(<AIOSettingsSection />);
	await screen.findByText(/started outside Orchestrator/);
	expect(screen.queryByRole("button", { name: "Stop dashboard" })).not.toBeInTheDocument();
});

it("pauses accounts if the dashboard stops after its status was read", async () => {
	mocks.post.mockImplementationOnce(async () => {
		dashboardRunning = false;
		return { response: { ok: false }, error: { code: "AIO_DASHBOARD_STOPPED", message: "Dashboard stopped" } };
	});
	show(<AIOAccountPanel nativeAuthBusy={false} />);
	await userEvent.click(await screen.findByRole("button", { name: "Switch to Work" }));
	await screen.findByText("AGY account management is paused");
});

it("does not fire onSwitched for a prior completed switch on mount or manual refresh", async () => {
	const onSwitched = vi.fn();
	accounts = { ...accounts, job: { action: "switch", state: "complete" } };
	show(<AIOAccountPanel nativeAuthBusy={false} onSwitched={onSwitched} />);
	const refreshButton = await screen.findByRole("button", { name: "Refresh AIO status" });
	expect(onSwitched).not.toHaveBeenCalled();
	await userEvent.click(refreshButton);
	await waitFor(() => expect(mocks.get.mock.calls.filter(([path]) => path.endsWith("/profiles"))).toHaveLength(2));
	expect(onSwitched).not.toHaveBeenCalled();
});
