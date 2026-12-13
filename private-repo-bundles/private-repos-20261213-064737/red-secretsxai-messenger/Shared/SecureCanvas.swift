import UIKit

/// Renders its content inside the layer a secure text field uses, which iOS blanks in screenshots and
/// screen recordings. This is an undocumented behaviour (it can change between iOS releases), so it is
/// defence in depth only: RevealSession's capture checks always run as well. `isShielded` reports
/// whether the secure layer was found on this iOS version.
final class SecureCanvasView: UIView {
    private let field = UITextField()
    let contentView = UIView()
    private(set) var isShielded = false

    override init(frame: CGRect) {
        super.init(frame: frame)
        field.isSecureTextEntry = true
        field.isUserInteractionEnabled = false
        field.translatesAutoresizingMaskIntoConstraints = false
        addSubview(field)
        NSLayoutConstraint.activate([
            field.leadingAnchor.constraint(equalTo: leadingAnchor), field.trailingAnchor.constraint(equalTo: trailingAnchor),
            field.topAnchor.constraint(equalTo: topAnchor), field.bottomAnchor.constraint(equalTo: bottomAnchor),
        ])
        contentView.translatesAutoresizingMaskIntoConstraints = false
        if let canvas = field.subviews.first(where: { String(describing: type(of: $0)).contains("Canvas") }) ?? field.subviews.first {
            canvas.isUserInteractionEnabled = false
            canvas.subviews.forEach { $0.removeFromSuperview() }
            canvas.addSubview(contentView)
            isShielded = true
            NSLayoutConstraint.activate([
                contentView.leadingAnchor.constraint(equalTo: leadingAnchor), contentView.trailingAnchor.constraint(equalTo: trailingAnchor),
                contentView.topAnchor.constraint(equalTo: topAnchor), contentView.bottomAnchor.constraint(equalTo: bottomAnchor),
            ])
        } else {
            addSubview(contentView)
            NSLayoutConstraint.activate([
                contentView.leadingAnchor.constraint(equalTo: leadingAnchor), contentView.trailingAnchor.constraint(equalTo: trailingAnchor),
                contentView.topAnchor.constraint(equalTo: topAnchor), contentView.bottomAnchor.constraint(equalTo: bottomAnchor),
            ])
        }
        accessibilityElementsHidden = true
    }

    required init?(coder: NSCoder) { fatalError("not used") }
}
