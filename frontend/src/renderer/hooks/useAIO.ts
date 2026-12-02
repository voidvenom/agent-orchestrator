import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { components } from "../../api/schema";
import { apiClient, apiErrorCode } from "../lib/api-client";
import { apiErrorException } from "../lib/api-error-exception";

export const AIO_GUIDE = "https://github.com/voidvenom/all-in-one#kurulum";
export const AIO_DASHBOARD = "http://127.0.0.1:8765";
const statusKey = ["aio-status"] as const;
const profilesKey = ["aio-profiles"] as const;

export function useAIOStatus(enabled = true) {
	return useQuery({
		queryKey: statusKey,
		enabled,
		queryFn: async ({ signal }) => {
			const { data, error } = await apiClient.GET("/api/v1/agents/agy/aio", { signal });
			if (!data) throw apiErrorException(error);
			return data;
		},
		// Refresh on focus, navigation and explicit actions; no idle timer.
		staleTime: 0,
		retry: false,
	});
}

export function useAIODashboardAction() {
	const client = useQueryClient();
	return useMutation({
		mutationFn: async (running: boolean) => {
			const { data, error } = await apiClient.PUT("/api/v1/agents/agy/aio/dashboard", { body: { running } });
			if (!data) throw apiErrorException(error);
			return data;
		},
		onSuccess: async (status) => {
			await client.cancelQueries({ queryKey: statusKey });
			client.setQueryData(statusKey, status);
			await client.invalidateQueries({ queryKey: profilesKey });
		},
		onError: () => client.invalidateQueries({ queryKey: statusKey }),
	});
}

export function useAIOProfiles() {
	return useQuery({
		queryKey: profilesKey,
		queryFn: async ({ signal }) => {
			const { data, error } = await apiClient.GET("/api/v1/agents/agy/aio/profiles", { signal });
			if (!data) throw apiErrorException(error);
			return data;
		},
		refetchInterval: ({ state }) => state.data?.job?.state === "running" ? 1_500 : false,
		retry: false,
	});
}

export function useAIOAction() {
	const queryClient = useQueryClient();
	return useMutation({
		mutationFn: async (body: components["schemas"]["AIOActionRequest"]) => {
			const { response, error } = await apiClient.POST("/api/v1/agents/agy/aio/profiles", { body });
			if (!response?.ok) throw apiErrorException(error);
		},
		onSettled: async (_data, error) => {
			await Promise.all([
				apiErrorCode(error?.cause) === "AIO_DASHBOARD_STOPPED" ? queryClient.invalidateQueries({ queryKey: statusKey }) : undefined,
				queryClient.invalidateQueries({ queryKey: profilesKey }),
			]);
		},
	});
}

export function aioStatusLabel(status: components["schemas"]["AIOStatusResponse"] | undefined) {
	if (!status) return "settings.aio.unknown";
	if (!status.supported) return "settings.aio.linuxOnlyShort";
	if (status.dashboardRunning) return "settings.aio.running";
	return status.installed ? "settings.aio.stopped" : "settings.aio.notInstalled";
}
