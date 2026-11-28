using System.Windows;
using QQTResourceTools.Core.Text;

namespace QQTMapRuleInspector;

public partial class App : System.Windows.Application
{
    public App()
    {
        CodePages.EnsureRegistered();
    }
}
