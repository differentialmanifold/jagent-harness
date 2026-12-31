import SwiftMath
import SwiftUI

struct ReplyText: View {
    let source: String
    @ScaledMetric private var fontSize: CGFloat = 17

    var body: some View {
        let blocks = Self.blocks(source, size: fontSize)
        VStack(alignment: .leading, spacing: 8) {
            ForEach(blocks.indices, id: \.self) { i in
                let block = blocks[i]
                if block.display {
                    ViewThatFits(in: .horizontal) {
                        block.text.fixedSize().frame(maxWidth: .infinity)
                        ScrollView(.horizontal) { block.text }
                    }
                } else {
                    block.text.lineSpacing(4)
                }
            }
        }
        .textSelection(.enabled)
        .accessibilityIdentifier("answer")
    }

    // Match code first so examples and shell snippets are never typeset.
    private static let tokens = try! NSRegularExpression(pattern: #"""
    (?msx)
      ^[\t ]*(`{3,}|~{3,}).*?(?:^[\t ]*\1[\t ]*$|\z)
    | (`+)[^\n]*?\2
    | (?<!\\)(
        \$\$.+?\$\$ | \\\[.+?\\\] | \\\(.+?\\\)
      | (?<![a-zA-Z0-9_$])\$(?![\s$])[^\n$`]+?(?<![\s\\])\$(?![a-zA-Z0-9_$])
    )
    """#)

    static func blocks(_ source: String, size: CGFloat) -> [(text: Text, display: Bool)] {
        var result: [(text: Text, display: Bool)] = []
        var start = source.startIndex

        func append(_ text: Text, display: Bool = false) {
            if !display, let last = result.last, !last.display {
                result[result.count - 1].text = Text("\(last.text)\(text)")
            } else {
                result.append((text, display))
            }
        }

        func appendMarkdown(to end: String.Index, beforeDisplay: Bool = false) {
            var part = source[start..<end]
            if result.last?.display == true && part.first == "\n" { part = part.dropFirst() }
            if beforeDisplay && part.last == "\n" { part = part.dropLast() }
            guard !part.isEmpty else { return }
            let rich = try? AttributedString(markdown: String(part), options: .init(interpretedSyntax: .inlineOnlyPreservingWhitespace))
            append(Text(rich ?? AttributedString(part)))
        }

        for match in tokens.matches(in: source, range: NSRange(source.startIndex..., in: source)) {
            guard let range = Range(match.range(at: 3), in: source) else { continue }
            let token = source[range]
            let display = token.hasPrefix("$$") || token.hasPrefix(#"\["#)
            let count = token.hasPrefix("$") && !display ? 1 : 2
            let latex = String(token.dropFirst(count).dropLast(count))
            appendMarkdown(to: range.lowerBound, beforeDisplay: display)
            let math = formula(latex, size: size, display: display) ?? Text(verbatim: String(token))
            append(math, display: display)
            start = range.upperBound
        }
        appendMarkdown(to: source.endIndex)
        return result
    }

    // Bound the drawing surface before allocating an image for an untrusted reply.
    static func formula(_ latex: String, size: CGFloat, display: Bool) -> Text? {
        let label = MTMathUILabel()
        label.fontSize = size
        label.labelMode = display ? .display : .text
        label.latex = latex
        let bounds = label.intrinsicContentSize
        guard label.error == nil, bounds.width > 0, bounds.height > 0,
              bounds.width <= 4096, bounds.height <= 1024, bounds.width * bounds.height <= 524_288 else { return nil }
        label.frame = CGRect(origin: .zero, size: bounds)
        label.layoutIfNeeded()
        guard let line = label.displayList else { return nil }
        let image = UIGraphicsImageRenderer(size: bounds).image { context in
            // SwiftMath uses Core Text's bottom-left origin.
            context.cgContext.translateBy(x: 0, y: bounds.height)
            context.cgContext.scaleBy(x: 1, y: -1)
            line.draw(context.cgContext)
        }
        return Text(Image(uiImage: image).renderingMode(.template))
            .baselineOffset(-line.descent)
            .accessibilityLabel(Text(verbatim: latex))
    }
}
