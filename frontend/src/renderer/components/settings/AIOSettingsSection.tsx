import { ExternalLink, Plus, RefreshCw } from "@/components/app-icons";
import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { AIO_DASHBOARD, AIO_GUIDE, aioStatusLabel, useAIOAction, useAIODashboardAction, useAIOProfiles, useAIOStatus } from "../../hooks/useAIO";
import { apiErrorCode } from "../../lib/api-client";
import { aoBridge } from "../../lib/bridge";
import { useUiStore } from "../../stores/ui-store";
import { Button } from "../ui/button";
import { Input } from "../ui/input";
import { SettingsSection } from "./SettingsSection";
import { HarnessDetailGroup, HarnessDetailRow, HarnessStateText } from "./harness/harness-ui";

export function AIOSettingsSection({ titleHidden }: { titleHidden?: boolean }) {
	const { t } = useTranslation();
	const status = useAIOStatus();
	const dashboard = useAIODashboardAction();
	const openSettings = useUiStore((state) => state.openGlobalSettings);
	const info = status.data;
	return <SettingsSection sectionId="aio" title={t("settings.aio.title")} titleHidden={titleHidden}>
		<p className="text-sm text-settings-muted">{t("settings.aio.linuxOnly")}</p>
		<HarnessDetailGroup title={t("settings.aio.dashboard")}>
			<HarnessDetailRow label={t("settings.aio.cli")} description={t("settings.aio.cliHint")}>
				<HarnessStateText tone={info?.installed ? "ok" : "off"}>{t(info ? info.installed ? "settings.aio.installed" : info.supported ? "settings.aio.notInstalled" : "settings.aio.linuxOnlyShort" : "settings.aio.unknown")}</HarnessStateText>
				<Button type="button" size="sm" variant="secondary" onClick={() => void aoBridge.app.openExternal(AIO_GUIDE)}>
					<ExternalLink aria-hidden="true" />{t(info?.installed ? "settings.aio.guide" : "settings.aio.install")}
				</Button>
			</HarnessDetailRow>
			<HarnessDetailRow label={t("settings.aio.dashboardStatus")} description={t(info?.dashboardRunning && !info.dashboardOwned ? "settings.aio.dashboardExternal" : "settings.aio.dashboardHint")}>
				<HarnessStateText tone={info?.dashboardRunning ? "ok" : "off"}>{t(aioStatusLabel(info))}</HarnessStateText>
				{info?.dashboardRunning && <Button type="button" size="sm" variant="secondary" onClick={() => void aoBridge.app.openExternal(AIO_DASHBOARD)}>{t("settings.aio.openDashboard")}</Button>}
				{(info?.dashboardOwned || (info?.installed && !info.dashboardRunning)) && <Button type="button" size="sm" variant="secondary" disabled={dashboard.isPending} onClick={() => dashboard.mutate(!info.dashboardOwned)}>
					{t(dashboard.isPending ? "settings.aio.workingDashboard" : info.dashboardOwned ? "settings.aio.stopDashboard" : "settings.aio.startDashboard")}
				</Button>}
				<Button type="button" size="icon-sm" variant="ghost" disabled={status.isFetching || dashboard.isPending} aria-label={t("settings.aio.refresh")} onClick={() => void status.refetch()}><RefreshCw aria-hidden="true" /></Button>
			</HarnessDetailRow>
			{info?.supported && !info.installed && <HarnessDetailRow label={t("settings.aio.installHint")} />}
			{info?.installed && <HarnessDetailRow label={t("settings.aio.profiles")}>
				<Button type="button" size="sm" variant="secondary" onClick={() => openSettings("harness", { focusAgentId: "agy", harnessView: "local" })}>{t("settings.aio.openAGY")}</Button>
			</HarnessDetailRow>}
		</HarnessDetailGroup>
		{dashboard.isError && <p role="alert" className="text-xs text-error">{t(dashboardErrorKey(apiErrorCode(dashboard.error.cause)))}</p>}
	</SettingsSection>;
}

function dashboardErrorKey(code: string | undefined) {
	switch (code) {
		case "AIO_DASHBOARD_EXTERNAL": return "settings.aio.dashboardExternal";
		case "AIO_DASHBOARD_PORT_IN_USE": return "settings.aio.dashboardPortInUse";
		case "AIO_ACTION_BLOCKED": return "settings.aio.dashboardBusy";
		case "AIO_DASHBOARD_STOP_FAILED": return "settings.aio.dashboardStopFailed";
		default: return "settings.aio.dashboardStartFailed";
	}
}

export function AIOAccountPanel({ nativeAuthBusy, onSwitched }: { nativeAuthBusy: boolean; onSwitched?: (() => void) | undefined }) {
	const { t } = useTranslation();
	const status = useAIOStatus();
	const openSettings = useUiStore((state) => state.openGlobalSettings);
	if (!status.data?.supported) return null;
	if (!status.data.installed) return <HarnessDetailGroup title={t("settings.aio.profiles")}>
		<HarnessDetailRow label={t("settings.aio.notInstalled")} description={t("settings.aio.cliHint")}>
			<Button type="button" size="sm" variant="secondary" onClick={() => openSettings("aio")}>{t("settings.aio.install")}</Button>
		</HarnessDetailRow>
	</HarnessDetailGroup>;
	if (!status.data.dashboardRunning || status.isError) return <AIOPausedRow />;
	return <AIOProfileList nativeAuthBusy={nativeAuthBusy} onSwitched={onSwitched} />;
}

function AIOPausedRow() {
	const { t } = useTranslation();
	const openSettings = useUiStore((state) => state.openGlobalSettings);
	return <HarnessDetailGroup title={t("settings.aio.profiles")}>
		<HarnessDetailRow label={t("settings.aio.accountPaused")} description={t("settings.aio.dashboardHint")}>
			<Button type="button" size="sm" variant="secondary" onClick={() => openSettings("aio")}>{t("settings.aio.openSettings")}</Button>
		</HarnessDetailRow>
	</HarnessDetailGroup>;
}

const failureKeys = {
	agy_running: "settings.aio.closeAGY",
	oauth_setup: "settings.aio.oauthSetup",
	timeout: "settings.aio.timeout",
	command_failed: "settings.aio.failed",
} as const;

function AIOProfileList({ nativeAuthBusy, onSwitched }: { nativeAuthBusy: boolean; onSwitched?: (() => void) | undefined }) {
	const { t } = useTranslation();
	const profiles = useAIOProfiles();
	const action = useAIOAction();
	const [captureName, setCaptureName] = useState("");
	const data = profiles.data;
	const job = data?.job;
	const switchPendingRef = useRef(false);
	useEffect(() => {
		if (job?.action === "switch" && job.state === "running") {
			switchPendingRef.current = true;
			return;
		}
		if (switchPendingRef.current && !action.isPending && !action.isError && job?.action === "switch" && job.state === "complete") {
			switchPendingRef.current = false;
			onSwitched?.();
			return;
		}
		if (action.isError || job?.state === "failed" || (job && job.action !== "switch")) {
			switchPendingRef.current = false;
		}
	}, [action.isError, action.isPending, job, onSwitched, profiles.dataUpdatedAt]);
	const busy = action.isPending || job?.state === "running";
	const unavailable = profiles.isError || data?.unavailable;
	const disabled = busy || nativeAuthBusy || !data?.keyringAvailable || unavailable;
	const name = captureName.trim();
	const canCapture = /^[A-Za-z0-9._-]{1,64}$/.test(name) && name !== "." && name !== "..";
	if (apiErrorCode(profiles.error?.cause) === "AIO_DASHBOARD_STOPPED" || apiErrorCode(action.error?.cause) === "AIO_DASHBOARD_STOPPED") return <AIOPausedRow />;
	return <div className="space-y-2">
		<HarnessDetailGroup title={t("settings.aio.profiles")} action={<Button type="button" size="icon-sm" variant="ghost" disabled={busy || profiles.isFetching} aria-label={t("settings.aio.refresh")} onClick={() => void profiles.refetch()}><RefreshCw aria-hidden="true" /></Button>}>
			<HarnessDetailRow label={t("settings.aio.addMethod")} description={t("settings.aio.globalLogin")}>
				<Button type="button" size="sm" disabled={disabled} onClick={() => action.mutate({ action: "login" })}>
					<Plus aria-hidden="true" />{t("settings.aio.add")}
				</Button>
			</HarnessDetailRow>
			{data?.profiles.map((profile) => <HarnessDetailRow key={profile.name} label={profile.label || profile.name} description={profile.email || undefined}>
				{profile.primary && <span className="text-xs text-settings-muted">{t("settings.aio.primary")}</span>}
				{profile.active && <HarnessStateText tone="ok">{t("settings.aio.active")}</HarnessStateText>}
				{profile.needsLogin && <HarnessStateText tone="error">{t("settings.aio.needsLogin")}</HarnessStateText>}
				{!profile.active && <Button type="button" size="sm" variant="secondary" disabled={disabled || profile.needsLogin} aria-label={t("settings.aio.switchTo", { name: profile.label || profile.name })} onClick={() => {
					switchPendingRef.current = true;
					action.mutate({ action: "switch", name: profile.name }, { onError: () => { switchPendingRef.current = false; } });
				}}>{t("settings.aio.switch")}</Button>}
			</HarnessDetailRow>)}
			{!busy && data?.profiles.length === 0 && !unavailable && <HarnessDetailRow label={t("settings.aio.empty")} />}
			<HarnessDetailRow label={t("settings.aio.nativeLogin")} description={t("settings.aio.captureHint")}>
				<Input className="h-8 w-40" aria-label={t("settings.aio.profileName")} placeholder={t("settings.aio.profileName")} maxLength={64} disabled={disabled} value={captureName} onChange={(event) => setCaptureName(event.target.value)} />
				<Button type="button" size="sm" variant="secondary" disabled={disabled || !canCapture} onClick={() => action.mutate({ action: "capture", name })}>{t("settings.aio.capture")}</Button>
			</HarnessDetailRow>
		</HarnessDetailGroup>
		{profiles.isPending && <p role="status" className="text-xs text-settings-muted">{t("settings.aio.loading")}</p>}
		{unavailable && <p role="alert" className="text-xs text-error">{t("settings.aio.unavailable")}</p>}
		{!busy && data && !unavailable && !data.keyringAvailable && <p role="alert" className="text-xs text-error">{t("settings.aio.keyring")}</p>}
		{action.isError && <p role="alert" className="text-xs text-error">{apiErrorCode(action.error.cause) === "AIO_AGY_RUNNING" ? t("settings.aio.closeAGY") : action.error.message}</p>}
		{busy && <p role="status" className="text-xs text-settings-muted">{t((job?.state === "running" ? job.action : action.variables?.action) === "login" ? "settings.aio.waitingForLogin" : "settings.aio.working")}</p>}
		{!busy && !action.isError && job?.state === "complete" && <p role="status" className="text-xs text-settings-label">{t("settings.aio.complete")}</p>}
		{!busy && !action.isError && job?.state === "failed" && <p role="alert" className="text-xs text-error">{t(job.reason ? failureKeys[job.reason] : "settings.aio.failed")}</p>}
	</div>;
}
