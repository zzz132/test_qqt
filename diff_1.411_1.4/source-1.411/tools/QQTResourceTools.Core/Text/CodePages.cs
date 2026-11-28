using System.Text;

namespace QQTResourceTools.Core.Text;

public static class CodePages
{
    private const int GbkCodePage = 936;

    private static int _initialized;

    public static void EnsureRegistered()
    {
        if (Interlocked.Exchange(ref _initialized, 1) == 1)
        {
            return;
        }

        Encoding.RegisterProvider(CodePagesEncodingProvider.Instance);
    }

    public static Encoding Gbk
    {
        get
        {
            EnsureRegistered();
            return Encoding.GetEncoding(GbkCodePage);
        }
    }
}

