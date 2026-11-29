import Foundation

@main
struct GateMain {
    static func main() {
        for path in CommandLine.arguments.dropFirst() {
            let url = URL(fileURLWithPath: path)
            let r = PPPDFText.extract(url)
            print("FILE:", (path as NSString).lastPathComponent)
            print("  chars:", r.text.count)
            print("  issue:", r.issue ?? "(none)")
            print("  head:", r.text.prefix(50).replacingOccurrences(of: "\n", with: "|"))
        }
    }
}
