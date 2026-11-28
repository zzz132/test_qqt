using System;
using System.IO;
using System.Reflection;
using System.Xml;
using System.Windows.Markup;
using System.Windows;
using System.Windows.Media;
using System.Windows.Media.Imaging;
using System.Windows.Threading;

internal static class WindowRenderer
{
    [STAThread]
    private static int Main(string[] args)
    {
        try
        {
            return Run(args);
        }
        catch (Exception exception)
        {
            Console.Error.WriteLine(exception.GetType().FullName + ": " + exception.Message);
            if (exception.InnerException != null)
                Console.Error.WriteLine(exception.InnerException.GetType().FullName + ": " + exception.InnerException.Message);
            return 1;
        }
    }

    private static int Run(string[] args)
    {
        if (args.Length != 6)
        {
            Console.Error.WriteLine("usage: WindowRenderer assembly type output width height app-xaml");
            return 2;
        }
        var assemblyPath = Path.GetFullPath(args[0]);
        var outputPath = Path.GetFullPath(args[2]);
        var width = Int32.Parse(args[3]);
        var height = Int32.Parse(args[4]);
        var assembly = Assembly.LoadFrom(assemblyPath);
        var type = assembly.GetType(args[1], true);
        // The production App queues OnStartup even without Application.Run.
        // Load the same resource definitions into a render-only Application so
        // dispatcher pumping cannot launch Client.exe or a modal error dialog.
        var application = new Application { ShutdownMode = ShutdownMode.OnExplicitShutdown };
        var document = new XmlDocument();
        document.Load(Path.GetFullPath(args[5]));
        var resources = document.CreateElement("ResourceDictionary", document.DocumentElement.NamespaceURI);
        foreach (XmlAttribute attribute in document.DocumentElement.Attributes)
            if (attribute.Prefix == "xmlns" || attribute.Name == "xmlns")
                resources.Attributes.Append((XmlAttribute)attribute.CloneNode(true));
        foreach (XmlNode child in document.DocumentElement.ChildNodes)
            if (child.LocalName == "Application.Resources")
                foreach (XmlNode resource in child.ChildNodes)
                    resources.AppendChild(resource.CloneNode(true));
        application.Resources = (ResourceDictionary)XamlReader.Parse(resources.OuterXml);
        var window = (Window)Activator.CreateInstance(type, true);
        try
        {
            window.Width = width;
            window.Height = height;
            window.WindowStartupLocation = WindowStartupLocation.Manual;
            window.Left = -20000;
            window.Top = -20000;
            window.ShowInTaskbar = false;
            window.Show();
            PumpDispatcher(TimeSpan.FromMilliseconds(500));
            window.UpdateLayout();
            var bitmap = new RenderTargetBitmap(width, height, 96, 96, PixelFormats.Pbgra32);
            bitmap.Render(window);
            var encoder = new PngBitmapEncoder();
            encoder.Frames.Add(BitmapFrame.Create(bitmap));
            Directory.CreateDirectory(Path.GetDirectoryName(outputPath));
            using (var stream = File.Create(outputPath)) encoder.Save(stream);
        }
        finally
        {
            window.Close();
            application.Shutdown();
        }
        return 0;
    }

    private static void PumpDispatcher(TimeSpan duration)
    {
        var frame = new DispatcherFrame();
        var timer = new DispatcherTimer(DispatcherPriority.Background)
        {
            Interval = duration
        };
        timer.Tick += delegate
        {
            timer.Stop();
            frame.Continue = false;
        };
        timer.Start();
        Dispatcher.PushFrame(frame);
    }
}
