using System;
using System.Collections.Generic;
using System.Linq;
using System.Net;
using System.Net.NetworkInformation;
using System.Net.Sockets;

namespace QQTang.Launcher.Wpf
{
    internal static class NetworkAddressService
    {
        public static IEnumerable<string> PrivateIPv4Candidates(IEnumerable<string> controllerCandidates)
        {
            var values = new SortedSet<string>(StringComparer.OrdinalIgnoreCase);
            if (controllerCandidates != null)
            {
                foreach (var candidate in controllerCandidates.Where(value => !String.IsNullOrWhiteSpace(value)))
                    values.Add(candidate.Trim());
            }
            try
            {
                foreach (var network in NetworkInterface.GetAllNetworkInterfaces())
                {
                    if (network.OperationalStatus != OperationalStatus.Up ||
                        network.NetworkInterfaceType == NetworkInterfaceType.Loopback) continue;
                    foreach (var address in network.GetIPProperties().UnicastAddresses)
                    {
                        if (address.Address.AddressFamily == AddressFamily.InterNetwork && IsPrivate(address.Address))
                            values.Add(address.Address.ToString());
                    }
                }
            }
            catch
            {
                // Controller candidates are enough when adapter discovery is unavailable.
            }
            return values;
        }

        public static bool IsPrivateText(string value)
        {
            IPAddress address;
            return IPAddress.TryParse((value ?? String.Empty).Trim(), out address) && IsPrivate(address);
        }

        public static bool IsValidIPv4(string value)
        {
            IPAddress address;
            return IPAddress.TryParse((value ?? String.Empty).Trim(), out address) &&
                   address.AddressFamily == AddressFamily.InterNetwork;
        }

        private static bool IsPrivate(IPAddress address)
        {
            var bytes = address.GetAddressBytes();
            return bytes.Length == 4 &&
                   (bytes[0] == 10 ||
                    (bytes[0] == 172 && bytes[1] >= 16 && bytes[1] <= 31) ||
                    (bytes[0] == 192 && bytes[1] == 168));
        }
    }
}
