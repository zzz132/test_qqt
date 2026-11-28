using System;

namespace QQTang.Launcher.Wpf
{
    internal sealed class NetworkSettings
    {
        public int schema_version { get; set; }
        public string mode { get; set; }
        public string server_ip { get; set; }
        public string client_server_ip { get; set; }
        public bool gm_remote { get; set; }
        public string activity_content_url { get; set; }
    }

    internal sealed class CoreStatus
    {
        public bool server_running { get; set; }
        public int server_pid { get; set; }
        public int client_count { get; set; }
        public NetworkSettings settings { get; set; }
        public string gm_url { get; set; }
    }

    internal sealed class CoreResponse
    {
        public bool ok { get; set; }
        public string message { get; set; }
        public CoreStatus status { get; set; }
        public string[] ip_candidates { get; set; }
        public string diagnostic_path { get; set; }
    }

    internal sealed class CoreCallResult
    {
        public CoreResponse Response { get; set; }
        public string Error { get; set; }

        public bool Succeeded
        {
            get { return Response != null && Response.ok; }
        }
    }
}
