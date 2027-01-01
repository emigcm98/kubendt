package main

import (
	"kubendt/handlers"

	"github.com/gin-gonic/gin"
	swaggerfiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
)

// Define REST routes
func SetupRoutes(router *gin.Engine) {
	// A backend still waiting for its cluster says so before anything else.
	// Then auth is the outer gate: reject unauthenticated requests first, then
	// the kubeconfig gate rejects cluster ops until a kubeconfig is loaded.
	router.Use(handlers.RequireClusterAnswered())
	router.Use(handlers.RequireAuth())
	router.Use(handlers.RequireKubeconfig())
	router.Use(handlers.RequireAccess())
	router.Use(handlers.RequireNoOtherEdit())

	router.GET("/healthz", handlers.Healthz)
	router.GET("/readyz", handlers.Readyz)
	router.GET("/version", handlers.Version)

	authGroup := router.Group("/auth")
	{
		authGroup.POST("/login", handlers.Login)
		authGroup.POST("/logout", handlers.Logout)
		authGroup.GET("/me", handlers.AuthMe)
		authGroup.GET("/sso/start", handlers.SSOStart)
		authGroup.GET("/sso/callback", handlers.SSOCallback)
		// One's own password: a session or the password itself, never a token.
		authGroup.PUT("/password", handlers.RequireSessionOrPassword(), handlers.ChangePassword)
		authGroup.GET("/quota", handlers.AuthQuota)

		// Token management: session or password only (never a bearer token),
		// so a leaked API token cannot mint or revoke tokens.
		tokens := authGroup.Group("/tokens")
		tokens.Use(handlers.RequireSessionOrPassword())
		{
			tokens.GET("", handlers.ListAPITokens)
			tokens.POST("", handlers.CreateAPIToken)
			tokens.DELETE("/:id", handlers.DeleteAPIToken)
		}
	}

	// The accounts: admins and the owner, over a session or the password.
	usersGroup := router.Group("/users")
	usersGroup.Use(handlers.RequireSessionOrPassword(), handlers.RequireAdmin())
	{
		usersGroup.GET("", handlers.ListUsers)
		usersGroup.POST("", handlers.CreateUser)
		usersGroup.PUT("/:name", handlers.UpdateUser)
		usersGroup.DELETE("/:name", handlers.DeleteUser)
		usersGroup.POST("/:name/password", handlers.ResetUserPassword)
		usersGroup.GET("/:name/namespaces", handlers.UserNamespaces)
	}

	// The settings the portal may change: admins read, the owner saves.
	settingsGroup := router.Group("/settings")
	settingsGroup.Use(handlers.RequireSessionOrPassword(), handlers.RequireAdmin())
	{
		settingsGroup.GET("", handlers.ListSettings)
		settingsGroup.PUT("", handlers.SaveSettings)
	}

	// The private registries: admins, over a session or the password.
	registriesGroup := router.Group("/registries")
	registriesGroup.Use(handlers.RequireSessionOrPassword(), handlers.RequireAdmin())
	{
		registriesGroup.GET("", handlers.ListRegistries)
		registriesGroup.POST("", handlers.CreateRegistry)
		registriesGroup.PUT("/:name", handlers.UpdateRegistry)
		registriesGroup.DELETE("/:name", handlers.DeleteRegistry)
		registriesGroup.GET("/:name/images", handlers.GetRegistryImages)
	}

	shellGroup := router.Group("/shell")
	{
		shellGroup.GET("/ws/:namespace/:podName", handlers.InteractiveShellWebSocket)
	}

	captureGroup := router.Group("/capture")
	{
		// Live packet capture on a pod interface (WebSocket stream)
		captureGroup.GET("/ws/:namespace/:podName/:interface", handlers.CaptureWebSocket)
		// Download the pcap a capture wrote (all, or ?frames= for a subset)
		captureGroup.GET("/pcap/:namespace/:podName/:container", handlers.DownloadCapturePcap)
		// Empty a stopped capture's pcap (Clear)
		captureGroup.POST("/clear/:namespace/:podName/:container", handlers.ClearCapture)
		// Full JSON dissection of one packet from a capture
		captureGroup.GET("/packet/:namespace/:podName/:container/:num", handlers.GetCapturePacketDetail)
	}

	traceGroup := router.Group("/trace")
	{
		// One-shot traceroute from a pod toward an IP/hostname (WebSocket stream
		// of hops already resolved to topology nodes).
		traceGroup.GET("/ws/:namespace/:podName", handlers.TraceWebSocket)
		// Same probe as a single JSON document (REST, for scripting/automation):
		// GET /trace/run/:namespace/:podName?dest=…&method=…&metrics=1&cycles=N
		traceGroup.GET("/run/:namespace/:podName", handlers.TraceReport)
	}

	iperfGroup := router.Group("/iperf")
	{
		// Throughput test (iperf3) from a pod toward an address of the namespace,
		// streamed interval by interval, and the same run as one JSON document.
		iperfGroup.GET("/ws/:namespace/:podName", handlers.IperfWebSocket)
		iperfGroup.GET("/run/:namespace/:podName", handlers.IperfReport)
	}

	podGroup := router.Group("/pods")
	{
		// 1. Get pod list
		podGroup.GET("/:namespace", handlers.ListPods)
		// 2. Restart pod (StatefulSet)
		podGroup.PATCH("/restart/:namespace/:podName", handlers.RestartPod)
		// 3. Get pod IP, MAC, NAT
		podGroup.GET("/ips/:namespace/:podName", handlers.GetInterfacesFromPod)
		// 4. Get Qdisc info, one interface or every interface of the pod
		podGroup.GET("/tc/:namespace/:podName/:interface", handlers.ShowQdisc)
		podGroup.GET("/tc/:namespace/:podName", handlers.ShowPodQdiscs)
		// 5. Get pod CPU/RAM metrics (requires metrics-server)
		podGroup.GET("/metrics/:namespace/:podName", handlers.GetPodMetrics)
		// 6. Kernel counters of every interface (bytes, packets, errors, drops)
		podGroup.GET("/counters/:namespace/:podName", handlers.GetPodInterfaceCounters)
		// Live reads of a pod's driver: routes, neighbours, protocol state.
		podGroup.GET("/inspect/:namespace/:podName", handlers.InspectPod)
		// 7. Container log as text, and as a stream that follows it
		podGroup.GET("/logs/:namespace/:podName", handlers.GetPodLogs)
		// A verb of its own, not /logs/ws: a namespace named "ws" could not read
		// its logs through /logs/:namespace otherwise (gin takes the static branch).
		podGroup.GET("/logstream/:namespace/:podName", handlers.PodLogsWebSocket)
		// 8. A port of the pod opened on the workers, and closed
		podGroup.POST("/expose/:namespace/:podName", handlers.ExposePodPort)
		podGroup.DELETE("/expose/:namespace/:podName/:port", handlers.UnexposePodPort)
	}

	nsGroup := router.Group("/namespaces")
	{
		// 1. List namespaces
		nsGroup.GET("/", handlers.ListNamespaces)
		nsGroup.GET("", handlers.ListNamespaces)
		// Namespace summary
		nsGroup.GET("/summary/:namespace", handlers.GetNamespaceSummary)
		// In-progress operation lock (cheap DB read; polled by the UI)
		nsGroup.GET("/operation/:namespace", handlers.GetNamespaceOperation)
		// Someone's edit of the lab: opened, kept by the browser, ended
		nsGroup.POST("/edit/:namespace", handlers.OpenEdit)
		nsGroup.PUT("/edit/:namespace", handlers.KeepEdit)
		nsGroup.DELETE("/edit/:namespace", handlers.EndEdit)
		// Namespace CPU/RAM metrics (per-pod + aggregated, requires metrics-server)
		nsGroup.GET("/metrics/:namespace", handlers.GetNamespaceMetrics)
		// 2. Create namespace
		nsGroup.POST("/", handlers.CreateNamespace)
		// 3. Delete namespace
		nsGroup.DELETE("/:namespace", handlers.DeleteNamespace)
		// 4. Get pod interface status
		nsGroup.GET("/ips/:namespace", handlers.GetInterfacesInNamespace)
		// Who may do what in it: read by anyone who sees it, written by its owner
		nsGroup.GET("/access/:namespace", handlers.GetNamespaceAccess)
		nsGroup.PUT("/access/:namespace", handlers.PutNamespaceAccess)
		// Whether its nodes may link to the external network, an admin's word
		nsGroup.PUT("/external/:namespace", handlers.PutNamespaceExternal)
		// Whether its nodes are configured through KubeNDT, its owner's word
		nsGroup.PUT("/configuration/:namespace", handlers.PutNamespaceConfiguration)
	}

	netGroup := router.Group("/network")
	{
		// Deploy Network
		netGroup.POST("/deploy-network/:namespace", handlers.DeployNetwork)
		// Clear all topology resources in namespace without deleting the namespace
		netGroup.DELETE("/clear-topology/:namespace", handlers.ClearTopology)
		// Modify Network (add/delete)
		netGroup.POST("/modify-network/:namespace", handlers.ModifyNetwork)
		// The modify that turns the lab into another topology, not applied
		netGroup.POST("/diff-network/:namespace", handlers.DiffNetwork)
		// Get Network deployment
		netGroup.GET("/get-network/:namespace", handlers.GetNetwork)
		// Links as realized on the cluster (veth / vxlan / external)
		netGroup.GET("/links/:namespace", handlers.GetLinks)
		netGroup.GET("/link-kinds", handlers.GetLinkKinds)
		netGroup.GET("/node-icons", handlers.GetNodeIcons)
		// The images of the private registries the namespace may use
		netGroup.GET("/images/:namespace", handlers.GetNamespaceImages)
		// What an image somebody wrote is, and whether it is there
		netGroup.GET("/image/:namespace", handlers.GetImage)
		// The icon of a node of a running lab
		netGroup.PUT("/node-icon/:namespace/:node", handlers.PutNodeIcon)
		// Save node positions
		netGroup.POST("/positions/:namespace", handlers.SaveNodePositions)
		// Get node positions
		netGroup.GET("/positions/:namespace", handlers.GetNodePositions)
		// The layout document, positions and annotations
		netGroup.GET("/layout/:namespace", handlers.GetLayout)
		netGroup.PUT("/layout/:namespace", handlers.PutLayout)
		// Configure Pods via DRIVERS (includes network config)
		netGroup.POST("/configure/:namespace", handlers.ConfigureNetwork)
		// The applied configuration as a configure request
		netGroup.GET("/export-conf/:namespace", handlers.ExportNetworkConf)
		// How rows of the applied configuration are taken away, nothing changed
		netGroup.POST("/undo-conf/:namespace", handlers.UndoConf)
	}

	// === File Control Routes ===
	router.POST("/file-ops/:namespace/folder", handlers.CreateFolder)
	router.POST("/file-ops/:namespace/import", handlers.ImportArchive)
	router.POST("/file-ops/:namespace/rename", handlers.RenameFile)
	router.GET("/file-ops/:namespace/export", handlers.ExportArchive)

	// === File Content Routes ===
	router.GET("/files/:namespace", handlers.ListFiles)
	router.DELETE("/files/:namespace", handlers.DeleteAllNamespaceFiles) // delete every file in the namespace
	router.POST("/files/:namespace/", handlers.UploadFile)
	router.GET("/files/:namespace/*filename", handlers.GetFileContent)
	router.PUT("/files/:namespace/*filename", handlers.UpdateFileContent)
	router.PUT("/file-meta/:namespace/*filename", handlers.UpdateFileMeta)
	router.DELETE("/files/:namespace/*filename", handlers.DeleteFile)

	driversGroup := router.Group("/drivers")
	{
		// List available drivers
		driversGroup.GET("/", handlers.GetDrivers)
		// Full info for a single driver (same per-item shape as GET /drivers/).
		driversGroup.GET("/:driver", handlers.GetDriver)
		// List persisted driver operations for namespace
		driversGroup.GET("/history/:namespace", handlers.GetNamespaceDriverOperationHistory)
		// List persisted driver operations for pod
		driversGroup.GET("/history/:namespace/:podName", handlers.GetPodDriverOperationHistory)
		// Delete one persisted driver operation by ID
		driversGroup.DELETE("/history/:id", handlers.DeleteDriverOperationHistory)
		// Delete persisted driver operations for one pod
		driversGroup.DELETE("/history/namespace/:namespace/pod/:podName", handlers.DeletePodDriverOperationHistory)
		// One operation of a pod's history, by the pod and its id
		driversGroup.DELETE("/history/namespace/:namespace/pod/:podName/:id", handlers.DeletePodDriverOperationHistoryEntry)
		// Delete persisted driver operations for a whole namespace
		driversGroup.DELETE("/history/namespace/:namespace", handlers.DeleteNamespaceDriverOperationHistory)
	}

	clusterGroup := router.Group("/cluster")
	{
		// Get cluster status and nodes info
		clusterGroup.GET("/status", handlers.GetClusterStatus)
		// Get a single node's detailed info
		clusterGroup.GET("/nodes/:name", handlers.GetClusterNodeDetail)
	}

	// The backend's own log, as it keeps it in memory since it started
	router.GET("/backend/logs", handlers.GetBackendLogs)

	// The state browser: every object KubeNDT creates or uses, read-only but
	// for what it marks as left over
	stateGroup := router.Group("/state")
	{
		stateGroup.GET("", handlers.GetClusterState)
		stateGroup.GET("/:namespace", handlers.GetNamespaceState)
		stateGroup.GET("/:namespace/:kind/:name", handlers.GetStateObject)
		stateGroup.DELETE("/:namespace/:kind/:name", handlers.DeleteStateOrphan)
	}

	kubeGroup := router.Group("/kube")
	{
		kubeGroup.GET("/config", handlers.GetKubeConfigInfo)
		kubeGroup.POST("/context", handlers.SetKubeContext)
	}

	// Swagger UI at /swagger. Custom index (filter on, no Explore topbar); spec
	// and assets delegated to gin-swagger.
	router.GET("/swagger/*any", handlers.SwaggerUI(ginSwagger.WrapHandler(swaggerfiles.Handler)))

}
