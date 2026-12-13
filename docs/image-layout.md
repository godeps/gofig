# Editable bitmap placement

Use SetImageLayout on a rectangle. The original bitmap remains embedded and editable. Passing an empty ImageLayout selects centered cover. The contain mode fits the whole image, stretch maps the entire source to the frame, and crop maps a normalized source rectangle to that frame. To pan a cover crop, provide a normalized Focus point. The crop is clamped to the image edges and computed for the current rectangle size. Apply placement again after changing the frame aspect ratio to recompute a focused crop.

Write retains the original archive members. For application-created documents with the default schema and only direct layer paint images, pass the previous image IDs to WritePrunedImages after removing or replacing fills. It checks all active fill and stroke paints, including shared images, and omits unused candidates in the output only. Use Write for imported or opaque documents that may reference images through other channels. Publish a new archive only after verifying the result. This workflow does not certify compatibility with the official Figma editor.

For pure Go previews, render.DrawImagePlacement accepts the original destination rectangle, decoded source and sampling fields of a render.Draw. It supports axis-aligned image placement only. The caller owns opacity, masks and effects.
